// go:build darwin && cgo

#import "native_files.h"
#import <Foundation/Foundation.h>
#include <string.h>

extern BOOL FCSecureRestore(NSURL *source, NSURL *destination, NSError **error);

static NSURL *FCFileURL(NSString *encoded) {
    NSData *data = [[[NSData alloc] initWithBase64EncodedString:encoded options:0] autorelease];
    if (!data || !data.length || memchr(data.bytes, 0, data.length))
        return nil;
    NSMutableData *terminated = [NSMutableData dataWithData:data];
    [terminated appendBytes:"\0" length:1];
    return [NSURL fileURLWithFileSystemRepresentation:terminated.bytes isDirectory:NO relativeToURL:nil];
}

static char *FCMoveFiles(const char *json, BOOL restore) {
    @autoreleasepool {
        NSData *input = [[NSString stringWithUTF8String:json] dataUsingEncoding:NSUTF8StringEncoding];
        NSArray *requests = [NSJSONSerialization JSONObjectWithData:input options:0 error:nil];
        if (![requests isKindOfClass:[NSArray class]])
            return NULL;
        NSMutableArray *results = [NSMutableArray arrayWithCapacity:requests.count];
        NSFileManager *manager = [NSFileManager defaultManager];
        for (NSDictionary *request in requests) {
            @try {
                NSError *error = nil;
                NSURL *source = FCFileURL(request[@"source_bytes"]);
                NSURL *trashURL = nil;
                BOOL ok;
                if (restore) {
                    NSURL *destination = FCFileURL(request[@"destination_bytes"]);
                    // moveItem refuses an existing destination, including a
                    // file created after the Go-side preflight check.
                    ok = [request[@"secure"] boolValue] ? FCSecureRestore(source, destination, &error)
                                                       : [manager moveItemAtURL:source toURL:destination error:&error];
                } else {
                    ok = [manager trashItemAtURL:source resultingItemURL:&trashURL error:&error];
                }
                [results addObject:@{
                    @"ok" : @(ok),
                    @"exists" : @((BOOL)(!ok && [error.domain isEqualToString:NSCocoaErrorDomain] &&
                                         error.code == NSFileWriteFileExistsError)),
                    @"trashPathBytes" : trashURL ? [[NSData dataWithBytes:trashURL.fileSystemRepresentation
                                                           length:strlen(trashURL.fileSystemRepresentation)] base64EncodedStringWithOptions:0] : @"",
                    @"error" : error.localizedDescription ?: @""
                }];
            } @catch (NSException *exception) {
                [results addObject:@{
                    @"ok" : @NO,
                    @"error" : exception.reason ?: @"Native file operation failed"
                }];
            }
        }
        NSData *output = [NSJSONSerialization dataWithJSONObject:results options:0 error:nil];
        if (!output)
            return NULL;
        NSString *value = [[[NSString alloc] initWithData:output encoding:NSUTF8StringEncoding] autorelease];
        return strdup(value.UTF8String);
    }
}

char *FCTrashFilesJSON(const char *json) { return FCMoveFiles(json, NO); }
char *FCRestoreFilesJSON(const char *json) { return FCMoveFiles(json, YES); }
