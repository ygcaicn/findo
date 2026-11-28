// go:build darwin && cgo

#import <Foundation/Foundation.h>
#include <copyfile.h>
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>

// Walk from / with no-follow opens. The final descriptors pin both parents
// through rename/copy even if a path component is renamed or replaced later.
static int FCOpenParent(const char *path, char **leaf, BOOL create) {
    if (!path || path[0] != '/') { errno = EINVAL; return -1; }
    int access = O_RDONLY;
#ifdef O_SEARCH
    // Restoring a known Trash URL needs search permission, not permission to
    // enumerate ~/.Trash. Keep no-follow, pinned descriptors for every parent.
    // Destination creation retains readable descriptors for directory fsync.
    if (!create) access = O_SEARCH;
#endif
    char *copy = strdup(path), *last = strrchr(copy, '/');
    *leaf = strdup(last + 1);
    *last = 0;
    int fd = open("/", access | O_DIRECTORY | O_CLOEXEC);
    char *state = NULL;
    for (char *part = strtok_r(copy, "/", &state); part && fd >= 0; part = strtok_r(NULL, "/", &state)) {
        if (!strcmp(part, ".") || !strcmp(part, "..")) { close(fd); fd = -1; errno = EINVAL; break; }
        int next = openat(fd, part, access | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
        if (next < 0 && errno == ENOENT && create) {
            int created = mkdirat(fd, part, 0755);
            if (!created && fsync(fd)) { int saved = errno; close(fd); free(copy); errno = saved; return -1; }
            if (!created || errno == EEXIST)
                next = openat(fd, part, access | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
        }
        int saved = errno;
        close(fd); fd = next; errno = saved;
    }
    free(copy);
    return fd;
}

static int FCRecordCopy(FILE *manifest, const char *relative, struct stat *version) {
    uint32_t length = (uint32_t)strlen(relative);
    if (fwrite(&length, sizeof(length), 1, manifest) != 1 ||
        fwrite(version, sizeof(*version), 1, manifest) != 1 ||
        fwrite(relative, 1, length, manifest) != length) return -1;
    return 0;
}

static int FCCopyEntry(int source, const char *name, int destination, const char *target, FILE *manifest, const char *relative) {
    struct stat before;
    if (fstatat(source, name, &before, AT_SYMLINK_NOFOLLOW)) return -1;
    if (S_ISLNK(before.st_mode)) {
        char link[PATH_MAX];
        ssize_t length = readlinkat(source, name, link, sizeof(link)-1);
        if (length < 0 || length >= sizeof(link)-1) { errno = EINVAL; return -1; }
        link[length] = 0;
        if (symlinkat(link, destination, target)) return -1;
        struct timespec times[] = {before.st_atimespec, before.st_mtimespec};
        if (utimensat(destination, target, times, AT_SYMLINK_NOFOLLOW)) return -1;
        struct stat after;
        if (fstatat(source, name, &after, AT_SYMLINK_NOFOLLOW) || before.st_ino != after.st_ino ||
            before.st_mtimespec.tv_sec != after.st_mtimespec.tv_sec ||
            before.st_mtimespec.tv_nsec != after.st_mtimespec.tv_nsec) { errno = EBUSY; return -1; }
        return FCRecordCopy(manifest, relative, &after);
    }
    if (!S_ISREG(before.st_mode) && !S_ISDIR(before.st_mode)) { errno = ENOTSUP; return -1; }
    BOOL directory = S_ISDIR(before.st_mode);
    int input = openat(source, name, O_RDONLY | O_NOFOLLOW | O_CLOEXEC | (directory ? O_DIRECTORY : 0));
    if (input < 0) return -1;
    struct stat opened;
    if (fstat(input, &opened) || opened.st_dev != before.st_dev || opened.st_ino != before.st_ino) {
        close(input); errno = EBUSY; return -1;
    }
    int output = -1, status = 0;
    if (directory) {
        status = mkdirat(destination, target, 0700);
        if (!status) output = openat(destination, target, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    } else {
        output = openat(destination, target, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
    }
    if (output < 0) status = -1;
    if (!status && directory) {
        int duplicate = dup(input);
        DIR *entries = duplicate >= 0 ? fdopendir(duplicate) : NULL;
        if (!entries) { if (duplicate >= 0) close(duplicate); status = -1; }
        else {
            struct dirent *entry;
            while ((entry = readdir(entries))) {
                if (!strcmp(entry->d_name, ".") || !strcmp(entry->d_name, "..")) continue;
                char *child = NULL;
                if (asprintf(&child, "%s/%s", relative, entry->d_name) < 0) { status = -1; break; }
                status = FCCopyEntry(input, entry->d_name, output, entry->d_name, manifest, child);
                free(child);
                if (status) break;
            }
            closedir(entries);
        }
    }
    if (!status) status = fcopyfile(input, output, NULL, directory ? COPYFILE_METADATA : COPYFILE_ALL);
    struct stat after;
    if (!status && (fstat(input, &after) || opened.st_ino != after.st_ino ||
        opened.st_size != after.st_size ||
        opened.st_mtimespec.tv_sec != after.st_mtimespec.tv_sec || opened.st_mtimespec.tv_nsec != after.st_mtimespec.tv_nsec ||
        opened.st_ctimespec.tv_sec != after.st_ctimespec.tv_sec || opened.st_ctimespec.tv_nsec != after.st_ctimespec.tv_nsec)) {
        status = -1; errno = EBUSY;
    }
    if (!status) status = fsync(output);
    if (!status) status = FCRecordCopy(manifest, relative, &after);
    int saved = errno;
    if (output >= 0) close(output);
    close(input); errno = saved;
    return status;
}

// The private, bounded-memory manifest records source identities in postorder.
// Never authorize deletion by comparing metadata with a different-volume copy.
static int FCRemoveCopied(int source, FILE *manifest) {
    if (fflush(manifest) || fseek(manifest, 0, SEEK_SET)) return -1;
    uint32_t length;
    while (fread(&length, sizeof(length), 1, manifest) == 1) {
        struct stat version, current;
        if (!length || length > PATH_MAX || fread(&version, sizeof(version), 1, manifest) != 1) { errno = EIO; return -1; }
        char relative[PATH_MAX+1];
        if (fread(relative, 1, length, manifest) != length) { errno = EIO; return -1; }
        relative[length] = 0;
        char *leaf = strrchr(relative, '/');
        int parent = dup(source);
        if (parent < 0) return -1;
        if (leaf) {
            *leaf++ = 0;
            char *state = NULL;
            for (char *part = strtok_r(relative, "/", &state); part; part = strtok_r(NULL, "/", &state)) {
                int next = openat(parent, part, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
                int saved = errno; close(parent); parent = next; errno = saved;
                if (parent < 0) return -1;
            }
        } else leaf = relative;
        int status = fstatat(parent, leaf, &current, AT_SYMLINK_NOFOLLOW);
        BOOL directory = S_ISDIR(version.st_mode);
        if (!status && (version.st_dev != current.st_dev || version.st_ino != current.st_ino ||
            version.st_mode != current.st_mode || (!directory &&
            (version.st_size != current.st_size ||
             version.st_mtimespec.tv_sec != current.st_mtimespec.tv_sec || version.st_mtimespec.tv_nsec != current.st_mtimespec.tv_nsec ||
             version.st_ctimespec.tv_sec != current.st_ctimespec.tv_sec || version.st_ctimespec.tv_nsec != current.st_ctimespec.tv_nsec)))) {
            status = -1; errno = EBUSY;
        }
        if (!status) status = unlinkat(parent, leaf, directory ? AT_REMOVEDIR : 0);
        int saved = errno; close(parent); errno = saved;
        if (status) return -1;
    }
    return ferror(manifest) ? -1 : 0;
}

BOOL FCSecureRestore(NSURL *source, NSURL *destination, NSError **error) {
    char *sourceName = NULL, *destinationName = NULL;
    int sourceParent = FCOpenParent(source.fileSystemRepresentation, &sourceName, NO);
    int destinationParent = sourceParent >= 0 ? FCOpenParent(destination.fileSystemRepresentation, &destinationName, YES) : -1;
    int status = -1;
    if (sourceParent >= 0 && destinationParent >= 0) {
        status = renameatx_np(sourceParent, sourceName, destinationParent, destinationName, RENAME_EXCL);
        if (status && errno == EXDEV) {
            FILE *manifest = tmpfile();
            if (manifest) {
                status = FCCopyEntry(sourceParent, sourceName, destinationParent, destinationName, manifest, sourceName);
                if (!status) status = fsync(destinationParent);
                if (!status) status = FCRemoveCopied(sourceParent, manifest);
                int saved = errno; fclose(manifest); errno = saved;
            }
        }
    }
    int saved = errno;
    if (sourceParent >= 0) close(sourceParent);
    if (destinationParent >= 0) close(destinationParent);
    free(sourceName); free(destinationName);
    if (status && error) *error = [NSError errorWithDomain:NSPOSIXErrorDomain code:saved userInfo:nil];
    return status == 0;
}
