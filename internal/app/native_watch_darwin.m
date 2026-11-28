//go:build darwin && cgo

#import "native_watch.h"
#import <CoreServices/CoreServices.h>
#import <Foundation/Foundation.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>
#include <uuid/uuid.h>

struct FCFileWatcher {
    FSEventStreamRef stream;
    dispatch_queue_t queue;
    pthread_mutex_t mutex;
    NSMutableDictionary *paths;
    BOOL rescan;
    BOOL restart;
    uint64_t lastID;
};

static void FCWatchCallback(ConstFSEventStreamRef stream, void *context, size_t count,
                            void *eventPaths, const FSEventStreamEventFlags flags[],
                            const FSEventStreamEventId ids[]) {
    FCFileWatcher *watcher = context;
    @autoreleasepool {
        NSArray *paths = (NSArray *)eventPaths;
        pthread_mutex_lock(&watcher->mutex);
        for (size_t i = 0; i < count; i++) {
            if (ids[i] > watcher->lastID) watcher->lastID = ids[i];
            if (flags[i] & (kFSEventStreamEventFlagRootChanged | kFSEventStreamEventFlagUnmount))
                watcher->restart = YES;
            if (flags[i] & (kFSEventStreamEventFlagMustScanSubDirs |
                            kFSEventStreamEventFlagUserDropped |
                            kFSEventStreamEventFlagKernelDropped |
                            kFSEventStreamEventFlagEventIdsWrapped |
                            kFSEventStreamEventFlagRootChanged |
                            kFSEventStreamEventFlagMount |
                            kFSEventStreamEventFlagUnmount)) {
                watcher->rescan = YES;
            }
            if (!(flags[i] & kFSEventStreamEventFlagHistoryDone)) {
                NSString *path = [paths[i] stringByStandardizingPath];
                watcher->paths[path] = @([watcher->paths[path] unsignedIntValue] | flags[i]);
            }
            if (watcher->paths.count > 8192) {
                watcher->rescan = YES;
                [watcher->paths removeAllObjects];
            }
        }
        pthread_mutex_unlock(&watcher->mutex);
    }
}

FCFileWatcher *FCWatchCreate(const char *rootsJSON) {
    return FCWatchCreateSince(rootsJSON, kFSEventStreamEventIdSinceNow, 0);
}

FCFileWatcher *FCWatchCreateSince(const char *rootsJSON, uint64_t since, int ignoreSelf) {
    @autoreleasepool {
        NSData *data = [[NSString stringWithUTF8String:rootsJSON] dataUsingEncoding:NSUTF8StringEncoding];
        NSArray *roots = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
        if (![roots isKindOfClass:[NSArray class]] || roots.count == 0)
            return NULL;
        FCFileWatcher *watcher = calloc(1, sizeof(FCFileWatcher));
        if (!watcher)
            return NULL;
        pthread_mutex_init(&watcher->mutex, NULL);
        watcher->paths = [[NSMutableDictionary alloc] init];
        watcher->queue = dispatch_queue_create("findo.fsevents", DISPATCH_QUEUE_SERIAL);
        FSEventStreamContext context = {0, watcher, NULL, NULL, NULL};
        watcher->stream = FSEventStreamCreate(NULL, FCWatchCallback, &context, (CFArrayRef)roots,
            since, 0.2,
            kFSEventStreamCreateFlagUseCFTypes | kFSEventStreamCreateFlagFileEvents |
            kFSEventStreamCreateFlagWatchRoot | kFSEventStreamCreateFlagNoDefer |
            (ignoreSelf ? kFSEventStreamCreateFlagIgnoreSelf : 0));
        if (watcher->stream) {
            FSEventStreamSetDispatchQueue(watcher->stream, watcher->queue);
            if (FSEventStreamStart(watcher->stream))
                return watcher;
        }
        FCWatchClose(watcher);
        return NULL;
    }
}

char *FCWatchPoll(FCFileWatcher *watcher) {
    @autoreleasepool {
        pthread_mutex_lock(&watcher->mutex);
        if (!watcher->rescan && watcher->paths.count == 0 && watcher->lastID == 0) {
            pthread_mutex_unlock(&watcher->mutex);
            return NULL;
        }
        NSDictionary *batch = @{ @"paths": watcher->paths.allKeys, @"flags": watcher->paths, @"rescan": @(watcher->rescan),
                                  @"restart": @(watcher->restart), @"last_id": @(watcher->lastID) };
        NSData *data = [NSJSONSerialization dataWithJSONObject:batch options:0 error:nil];
        [watcher->paths removeAllObjects];
        watcher->rescan = NO;
        watcher->restart = NO;
        watcher->lastID = 0;
        pthread_mutex_unlock(&watcher->mutex);
        // Serialization failure must invalidate results rather than lose events.
        if (!data)
            return strdup("{\"rescan\":true}");
        NSString *json = [[[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding] autorelease];
        return strdup(json.UTF8String);
    }
}

uint64_t FCWatchCurrentID(void) { return FSEventsGetCurrentEventId(); }

char *FCWatchHostID(void) {
    uuid_t identifier;
    struct timespec timeout = {1, 0};
    if (gethostuuid(identifier, &timeout) != 0) return NULL;
    char value[37];
    uuid_unparse_lower(identifier, value);
    return strdup(value);
}

char *FCWatchVolumeID(const char *path) {
    struct stat info;
    if (stat(path, &info) != 0) return NULL;
    CFUUIDRef identifier = FSEventsCopyUUIDForDevice(info.st_dev);
    if (!identifier) return NULL;
    CFStringRef value = CFUUIDCreateString(NULL, identifier);
    char buffer[128];
    Boolean ok = CFStringGetCString(value, buffer, sizeof(buffer), kCFStringEncodingUTF8);
    CFRelease(value);
    CFRelease(identifier);
    return ok ? strdup(buffer) : NULL;
}

void FCWatchClose(FCFileWatcher *watcher) {
    if (!watcher)
        return;
    if (watcher->stream) {
        FSEventStreamStop(watcher->stream);
        FSEventStreamInvalidate(watcher->stream);
        // Wait for callbacks using context before releasing it.
        dispatch_sync(watcher->queue, ^{});
        FSEventStreamRelease(watcher->stream);
    }
    dispatch_release(watcher->queue);
    [watcher->paths release];
    pthread_mutex_destroy(&watcher->mutex);
    free(watcher);
}
