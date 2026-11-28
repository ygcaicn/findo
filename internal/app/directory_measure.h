#ifndef FINDO_DIRECTORY_MEASURE_H
#define FINDO_DIRECTORY_MEASURE_H

#include <stdint.h>

typedef struct FindoSizeWalk FindoSizeWalk;
typedef struct {
    const char *path;
    int64_t size;
    int64_t seconds;
    int64_t nanos;
    int error;
} FindoSizeEvent;

enum { FINDO_SIZE_DONE, FINDO_SIZE_ENTER, FINDO_SIZE_TOTAL, FINDO_SIZE_YIELD };

FindoSizeWalk *FindoSizeOpen(const char *path, int *error);
int FindoSizeNext(FindoSizeWalk *walk, FindoSizeEvent *event);
int FindoSizeSkip(FindoSizeWalk *walk, int64_t size, int64_t seconds, int64_t nanos);
void FindoSizeClose(FindoSizeWalk *walk);

#endif
