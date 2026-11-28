#include "directory_measure.h"
#include <errno.h>
#include <fts.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>

typedef struct FindoSizeFrame {
    struct FindoSizeFrame *parent;
    int64_t size;
    struct timespec modified;
} FindoSizeFrame;

struct FindoSizeWalk {
    FTS *tree;
    FTSENT *entry;
    FindoSizeFrame *frame;
    char *root;
    char *paths[2];
};

static void add_size(FindoSizeFrame *parent, int64_t size, struct timespec modified) {
    parent->size += size;
    if (modified.tv_sec > parent->modified.tv_sec ||
        (modified.tv_sec == parent->modified.tv_sec && modified.tv_nsec > parent->modified.tv_nsec)) {
        parent->modified = modified;
    }
}

FindoSizeWalk *FindoSizeOpen(const char *path, int *error) {
    FindoSizeWalk *walk = calloc(1, sizeof(*walk));
    if (!walk) {
        *error = ENOMEM;
        return NULL;
    }
    walk->root = strdup(path);
    if (!walk->root) {
        *error = ENOMEM;
        free(walk);
        return NULL;
    }
    walk->paths[0] = walk->root;
    // Changing the process cwd is unsafe while Go and other scans are running.
    walk->tree = fts_open(walk->paths, FTS_PHYSICAL | FTS_NOCHDIR, NULL);
    if (!walk->tree) {
        *error = errno;
        free(walk->root);
        free(walk);
        return NULL;
    }
    return walk;
}

int FindoSizeNext(FindoSizeWalk *walk, FindoSizeEvent *event) {
    memset(event, 0, sizeof(*event));
    // Bound each native call so cancellation also works in a very wide folder.
    for (int count = 0; count < 1024; count++) {
        errno = 0;
        FTSENT *entry = fts_read(walk->tree);
        walk->entry = entry;
        if (!entry) {
            event->error = errno;
            event->path = walk->root;
            return event->error ? -1 : FINDO_SIZE_DONE;
        }
        event->path = entry->fts_path;
        switch (entry->fts_info) {
        case FTS_D: {
            FindoSizeFrame *frame = calloc(1, sizeof(*frame));
            if (!frame) {
                event->error = ENOMEM;
                return -1;
            }
            frame->parent = walk->frame;
            frame->modified = entry->fts_statp->st_mtimespec;
            walk->frame = frame;
            entry->fts_pointer = frame;
            return FINDO_SIZE_ENTER;
        }
        case FTS_DP: {
            FindoSizeFrame *frame = entry->fts_pointer;
            if (!frame || frame != walk->frame) {
                event->error = EIO;
                return -1;
            }
            event->size = frame->size;
            event->seconds = frame->modified.tv_sec;
            event->nanos = frame->modified.tv_nsec;
            walk->frame = frame->parent;
            if (frame->parent) {
                add_size(frame->parent, frame->size, frame->modified);
            }
            free(frame);
            entry->fts_pointer = NULL;
            return FINDO_SIZE_TOTAL;
        }
        case FTS_F:
            if (walk->frame) {
                add_size(walk->frame, entry->fts_statp->st_size, entry->fts_statp->st_mtimespec);
            }
            break;
        case FTS_SL:
        case FTS_SLNONE:
        case FTS_DOT:
            break;
        case FTS_DNR:
        case FTS_ERR:
        case FTS_NS:
        case FTS_DC:
            event->error = entry->fts_errno ? entry->fts_errno : EIO;
            return -1;
        default:
            if (walk->frame && entry->fts_statp) {
                add_size(walk->frame, 0, entry->fts_statp->st_mtimespec);
            }
            break;
        }
    }
    return FINDO_SIZE_YIELD;
}

int FindoSizeSkip(FindoSizeWalk *walk, int64_t size, int64_t seconds, int64_t nanos) {
    if (!walk->entry || walk->entry->fts_info != FTS_D || !walk->frame) {
        return EINVAL;
    }
    walk->frame->size = size;
    walk->frame->modified.tv_sec = seconds;
    walk->frame->modified.tv_nsec = nanos;
    if (fts_set(walk->tree, walk->entry, FTS_SKIP) != 0) {
        return errno ? errno : EIO;
    }
    return 0;
}

void FindoSizeClose(FindoSizeWalk *walk) {
    fts_close(walk->tree);
    while (walk->frame) {
        FindoSizeFrame *frame = walk->frame;
        walk->frame = frame->parent;
        free(frame);
    }
    free(walk->root);
    free(walk);
}
