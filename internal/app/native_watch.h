#ifndef FINDO_NATIVE_WATCH_H
#define FINDO_NATIVE_WATCH_H
#include <stdint.h>

typedef struct FCFileWatcher FCFileWatcher;
FCFileWatcher *FCWatchCreate(const char *rootsJSON);
FCFileWatcher *FCWatchCreateSince(const char *rootsJSON, uint64_t since, int ignoreSelf);
uint64_t FCWatchCurrentID(void);
char *FCWatchHostID(void);
char *FCWatchVolumeID(const char *path);
char *FCWatchPoll(FCFileWatcher *watcher);
void FCWatchClose(FCFileWatcher *watcher);

#endif
