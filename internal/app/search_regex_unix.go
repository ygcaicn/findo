//go:build (darwin || linux) && cgo

package app

/*
#cgo linux LDFLAGS: -pthread
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <regex.h>
#include <fnmatch.h>
#include <locale.h>
#ifdef __APPLE__
#include <xlocale.h>
#endif
#include <pthread.h>
#include <stdlib.h>
#include <string.h>

typedef struct { regex_t value; } FindoRegex;

static locale_t findo_locale;
static pthread_once_t findo_locale_once = PTHREAD_ONCE_INIT;
static void FindoInitLocale(void) {
    findo_locale = newlocale(LC_ALL_MASK, "", NULL);
}
static locale_t FindoUseLocale(void) {
    pthread_once(&findo_locale_once, FindoInitLocale);
    return findo_locale ? uselocale(findo_locale) : (locale_t)0;
}
static void FindoRestoreLocale(locale_t previous) {
    if (previous) uselocale(previous);
}

static int FindoGlobMatch(const char *pattern, const char *path, int insensitive) {
    locale_t previous = FindoUseLocale();
    int matched = fnmatch(pattern, path, insensitive ? FNM_CASEFOLD : 0) == 0;
    FindoRestoreLocale(previous);
    return matched;
}

static FindoRegex *FindoRegexCompile(const char *pattern, char **error) {
    FindoRegex *compiled = calloc(1, sizeof(*compiled));
    if (!compiled) {
        *error = strdup("out of memory");
        return NULL;
    }
#ifdef __linux__
    // GNU find's default -regex dialect is Emacs. Restore the global syntax
    // after compilation; Go serializes our calls which use this interface.
    locale_t previous_locale = FindoUseLocale();
    reg_syntax_t previous = re_set_syntax(RE_SYNTAX_EMACS);
    const char *message = re_compile_pattern(pattern, strlen(pattern), &compiled->value);
    re_set_syntax(previous);
    FindoRestoreLocale(previous_locale);
    if (message) {
        *error = strdup(message);
        regfree(&compiled->value);
        free(compiled);
        return NULL;
    }
#else
    // BSD find defaults to case-sensitive basic regular expressions.
    locale_t previous = FindoUseLocale();
    int code = regcomp(&compiled->value, pattern, 0);
    FindoRestoreLocale(previous);
    if (code) {
        size_t length = regerror(code, &compiled->value, NULL, 0);
        *error = malloc(length);
        if (*error) regerror(code, &compiled->value, *error, length);
        free(compiled);
        return NULL;
    }
#endif
    return compiled;
}

static int FindoRegexMatch(FindoRegex *compiled, const char *path) {
    locale_t previous = FindoUseLocale();
    regmatch_t match;
    int matched = regexec(&compiled->value, path, 1, &match, 0) == 0 &&
        match.rm_so == 0 && match.rm_eo == (regoff_t)strlen(path);
    FindoRestoreLocale(previous);
    return matched;
}

static void FindoRegexFree(FindoRegex *compiled) {
    regfree(&compiled->value);
    free(compiled);
}
*/
import "C"

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"
)

var findRegexCompileMu sync.Mutex

type findRegexp struct{ compiled *C.FindoRegex }
type findGlob struct{ pattern *C.char }

func compileFindGlob(value string, filename, insensitive bool) (searchMatcher, error) {
	if strings.IndexByte(value, 0) >= 0 {
		return nil, fmt.Errorf("glob contains NUL")
	}
	glob := &findGlob{C.CString(value)}
	runtime.SetFinalizer(glob, func(glob *findGlob) { C.free(unsafe.Pointer(glob.pattern)) })
	var fold C.int
	if insensitive {
		fold = 1
	}
	return func(entry searchEntry) bool {
		candidate := entry.full
		if entry.findPath != "" {
			candidate = entry.findPath
		}
		if filename {
			candidate = entry.file.name
			if candidate == "" {
				candidate = filepath.Base(entry.full)
			}
		}
		path := C.CString(candidate)
		matched := C.FindoGlobMatch(glob.pattern, path, fold) != 0
		C.free(unsafe.Pointer(path))
		runtime.KeepAlive(glob)
		return matched
	}, nil
}

func compileFindRegexp(value string) (searchMatcher, error) {
	if strings.IndexByte(value, 0) >= 0 {
		return nil, fmt.Errorf("regex contains NUL")
	}
	pattern := C.CString(value)
	defer C.free(unsafe.Pointer(pattern))
	var message *C.char
	findRegexCompileMu.Lock()
	compiled := C.FindoRegexCompile(pattern, &message)
	findRegexCompileMu.Unlock()
	if compiled == nil {
		if message == nil {
			return nil, fmt.Errorf("cannot compile find regex")
		}
		defer C.free(unsafe.Pointer(message))
		return nil, fmt.Errorf("%s", C.GoString(message))
	}
	regex := &findRegexp{compiled}
	runtime.SetFinalizer(regex, func(regex *findRegexp) { C.FindoRegexFree(regex.compiled) })
	return func(entry searchEntry) bool {
		candidate := entry.full
		if entry.findPath != "" {
			candidate = entry.findPath
		}
		path := C.CString(candidate)
		matched := C.FindoRegexMatch(regex.compiled, path) != 0
		C.free(unsafe.Pointer(path))
		runtime.KeepAlive(regex)
		return matched
	}, nil
}
