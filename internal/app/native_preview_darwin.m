// go:build darwin && cgo

#import "native_preview.h"
#import <AVFoundation/AVFoundation.h>
#import <AVKit/AVKit.h>
#import <Cocoa/Cocoa.h>
#import <Quartz/Quartz.h>
#include <math.h>
#include <unistd.h>

@interface FCPreviewController
    : NSObject <NSApplicationDelegate, QLPreviewPanelDataSource, QLPreviewPanelDelegate>
@property(nonatomic, retain) NSURL *url;
@property(nonatomic, retain) QLPreviewPanel *panel;
@property(nonatomic, retain) NSWindow *playerWindow;
@property(nonatomic, retain) AVPlayerView *playerView;
@property(nonatomic, copy) NSString *mode;
@property(nonatomic) unsigned long long requestID;
@property(nonatomic) BOOL shown;
@property(nonatomic) BOOL closing;
@property(nonatomic) BOOL updating;
@property(nonatomic) BOOL hasWindowFrame;
@property(nonatomic) BOOL spaceHeld;
@property(nonatomic) NSRect windowFrame;
@property(nonatomic, retain) NSValue *defaultQuickLookFrame;
@property(nonatomic, retain) NSValue *defaultPlayerFrame;
- (void)request:(NSDictionary *)message;
- (BOOL)handleKey:(NSEvent *)event;
- (void)sendListKey:(NSString *)key;
- (BOOL)handleTitleBarDoubleClick:(NSEvent *)event;
- (void)resetWindowFrame;
- (void)restoreWindowFrame;
- (void)closePreview;
- (BOOL)isVideo;
- (NSWindow *)activeWindow;
- (void)rememberWindowFrame;
- (void)keepPreviewOnTop;
- (void)schedulePreviewOnTop;
@end

static FCPreviewController *FCController;

static void FCKeepPreviewOnTop(NSWindow *window) {
    if ([window isKindOfClass:[NSPanel class]] && ![(NSPanel *)window isFloatingPanel])
        [(NSPanel *)window setFloatingPanel:YES];
    if (window.level != NSFloatingWindowLevel)
        window.level = NSFloatingWindowLevel;
    if (window.hidesOnDeactivate)
        window.hidesOnDeactivate = NO;
}

static NSScreen *FCScreenForFrame(NSRect frame) {
    NSScreen *target = [NSScreen mainScreen];
    CGFloat largestArea = 0;
    for (NSScreen *screen in [NSScreen screens]) {
        NSRect overlap = NSIntersectionRect(frame, screen.visibleFrame);
        CGFloat area = overlap.size.width * overlap.size.height;
        if (area > largestArea) {
            target = screen;
            largestArea = area;
        }
    }
    return target;
}

static void FCEmit(NSDictionary *message) {
    NSData *data = [NSJSONSerialization dataWithJSONObject:message options:0 error:nil];
    if (data) {
        fwrite(data.bytes, 1, data.length, stdout);
        fputc('\n', stdout);
        fflush(stdout);
    }
}

static NSString *FCListKey(NSEvent *event) {
    NSEventModifierFlags modifiers =
        event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagControl |
                               NSEventModifierFlagOption | NSEventModifierFlagShift);
    if (modifiers == NSEventModifierFlagShift) {
        switch (event.keyCode) {
        case 5:
            return @"G";
        case 38:
            return @"J";
        case 40:
            return @"K";
        case 123:
            return @"shift+left";
        case 124:
            return @"shift+right";
        case 125:
            return @"shift+down";
        case 126:
            return @"shift+up";
        case 115:
            return @"shift+home";
        case 119:
            return @"shift+end";
        default:
            return nil;
        }
    }
    if (modifiers != 0)
        return nil;
    NSString *characters = event.charactersIgnoringModifiers;
    if (characters.length == 1 && [characters characterAtIndex:0] >= '0' &&
        [characters characterAtIndex:0] <= '9')
        return characters;
    switch (event.keyCode) {
    case 38:
        return @"j";
    case 40:
        return @"k";
    case 4:
        return @"h";
    case 37:
        return @"l";
    case 2:
        return @"d";
    case 32:
        return @"u";
    case 0:
        return @"a";
    case 31:
        return @"o";
    case 7:
        return @"x";
    case 8:
        return @"c";
    case 16:
        return @"y";
    case 1:
        return @"s";
    case 15:
        return @"r";
    case 5:
        return @"g";
    case 48:
        return @"tab";
    case 51:
    case 117:
        return @"backspace";
    case 115:
        return @"home";
    case 119:
        return @"end";
    case 116:
        return @"pgup";
    case 121:
        return @"pgdown";
    case 123:
        return @"left";
    case 124:
        return @"right";
    case 125:
        return @"down";
    case 126:
        return @"up";
    default:
        return nil;
    }
}

static NSString *FCSelectingKey(NSString *key) {
    if ([key hasPrefix:@"shift+"])
        return key;
    return @{
        @"j" : @"shift+down",
        @"k" : @"shift+up",
        @"J" : @"shift+down",
        @"K" : @"shift+up",
        @"left" : @"shift+left",
        @"right" : @"shift+right",
        @"down" : @"shift+down",
        @"up" : @"shift+up",
        @"home" : @"shift+home",
        @"end" : @"shift+end"
    }[key];
}

// QLPreviewPanel itself cannot be subclassed. Handle local key events in
// NSApplication before the media preview consumes Space or arrow keys.
@interface FCPreviewApplication : NSApplication
@end

@implementation FCPreviewApplication
- (void)sendEvent:(NSEvent *)event {
    if ([FCController handleTitleBarDoubleClick:event])
        return;
    if ((event.type == NSEventTypeKeyDown || event.type == NSEventTypeKeyUp) &&
        [FCController handleKey:event])
        return;
    [super sendEvent:event];
}
- (BOOL)acceptsPreviewPanelControl:(QLPreviewPanel *)panel {
    return FCController != nil;
}
- (void)beginPreviewPanelControl:(QLPreviewPanel *)panel {
    panel.dataSource = FCController;
    panel.delegate = FCController;
}
- (void)endPreviewPanelControl:(QLPreviewPanel *)panel {
    if (panel.dataSource == FCController)
        panel.dataSource = nil;
    if (panel.delegate == FCController)
        panel.delegate = nil;
}
@end

@implementation FCPreviewController
- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    // Quick Look may hide its shared panel without sending windowWillClose.
    [NSTimer scheduledTimerWithTimeInterval:0.15
                                     target:self
                                   selector:@selector(checkVisibility:)
                                   userInfo:nil
                                    repeats:YES];
}
- (NSDictionary *)event:(NSString *)type {
    NSMutableDictionary *event = [@{
        @"type" : type,
        @"id" : @(self.requestID),
        @"path" : self.url.path ?: @"",
        @"mode" : self.mode ?: @"quicklook",
        @"pid" : @(getpid())
    } mutableCopy];
    if (self.url) {
        const char *path = self.url.fileSystemRepresentation;
        event[@"path_bytes"] = [[NSData dataWithBytes:path length:strlen(path)] base64EncodedStringWithOptions:0];
    }
    if (self.hasWindowFrame) {
        NSRect frame = self.windowFrame;
        event[@"frame"] = @{
            @"x" : @(frame.origin.x),
            @"y" : @(frame.origin.y),
            @"width" : @(frame.size.width),
            @"height" : @(frame.size.height)
        };
    }
    return [event autorelease];
}
- (NSWindow *)activeWindow {
    return [self.mode isEqualToString:@"player"] ? self.playerWindow : self.panel;
}
- (BOOL)handleTitleBarDoubleClick:(NSEvent *)event {
    if (self.closing || !self.shown ||
        (event.type != NSEventTypeLeftMouseDown && event.type != NSEventTypeLeftMouseUp) ||
        event.clickCount != 2)
        return NO;
    NSWindow *window = [self activeWindow];
    if (event.window != window)
        return NO;
    NSPoint point = event.locationInWindow;
    CGFloat titleBottom = NSMaxY(window.contentLayoutRect);
    NSButton *closeButton = [window standardWindowButton:NSWindowCloseButton];
    if (closeButton) {
        NSRect button = [closeButton convertRect:closeButton.bounds toView:nil];
        CGFloat topInset = NSHeight(window.frame) - NSMaxY(button);
        titleBottom = MIN(titleBottom, NSMinY(button) - topInset);
    }
    NSRect title = NSMakeRect(0, titleBottom, NSWidth(window.frame), NSHeight(window.frame) - titleBottom);
    if (!NSPointInRect(point, title))
        return NO;
    NSWindowButton buttons[] = {NSWindowCloseButton, NSWindowMiniaturizeButton, NSWindowZoomButton};
    for (NSInteger index = 0; index < 3; index++) {
        NSButton *button = [window standardWindowButton:buttons[index]];
        if (button && !button.isHidden && NSPointInRect(point, [button convertRect:button.bounds toView:nil]))
            return NO;
    }
    if (event.type == NSEventTypeLeftMouseDown)
        [self resetWindowFrame];
    return YES;
}
- (void)resetWindowFrame {
    NSValue *defaultFrame =
        [self.mode isEqualToString:@"player"] ? self.defaultPlayerFrame : self.defaultQuickLookFrame;
    if (!defaultFrame)
        return;
    NSWindow *window = [self activeWindow];
    NSRect frame = defaultFrame.rectValue;
    self.updating = YES;
    [window setFrame:[window constrainFrameRect:frame toScreen:FCScreenForFrame(frame)] display:YES];
    [self rememberWindowFrame];
    self.updating = NO;
    FCKeepPreviewOnTop(window);
    FCEmit([self event:@"frame"]);
}
- (void)keepPreviewOnTop {
    NSWindow *window = [self activeWindow];
    if (self.shown && !self.closing && window.isVisible)
        FCKeepPreviewOnTop(window);
}
- (void)schedulePreviewOnTop {
    // Quick Look may reset its panel's level during resizing or deactivation.
    // Apply our policy after AppKit finishes handling the current transition.
    dispatch_async(dispatch_get_main_queue(), ^{
        [self keepPreviewOnTop];
    });
}
- (void)applicationDidResignActive:(NSNotification *)notification {
    self.spaceHeld = NO;
    [self schedulePreviewOnTop];
}
- (void)windowDidResignKey:(NSNotification *)notification {
    if (notification.object == [self activeWindow]) {
        self.spaceHeld = NO;
        [self schedulePreviewOnTop];
    }
}
- (void)windowDidEndLiveResize:(NSNotification *)notification {
    if (notification.object == [self activeWindow]) {
        [self rememberWindowFrame];
        FCEmit([self event:@"frame"]);
        [self schedulePreviewOnTop];
    }
}
- (BOOL)windowShouldZoom:(NSWindow *)window toFrame:(NSRect)frame {
    if (window == [self activeWindow]) {
        self.windowFrame = frame;
        self.hasWindowFrame = YES;
    }
    return YES;
}
- (void)rememberWindowFrame {
    NSWindow *window = [self activeWindow];
    if (window.isVisible) {
        self.windowFrame = window.frame;
        self.hasWindowFrame = YES;
    }
}
- (void)restoreWindowFrame {
    NSWindow *window = [self activeWindow];
    if (!self.shown || self.closing || self.updating || !self.hasWindowFrame || !window.isVisible ||
        window.inLiveResize || ([NSEvent pressedMouseButtons] & 1) != 0 ||
        NSEqualRects(window.frame, self.windowFrame))
        return;
    self.updating = YES;
    [window setFrame:[window constrainFrameRect:self.windowFrame toScreen:FCScreenForFrame(self.windowFrame)]
             display:YES];
    [self rememberWindowFrame];
    self.updating = NO;
    FCEmit([self event:@"frame"]);
}
- (void)windowFrameChanged:(NSNotification *)notification {
    if (self.shown && !self.closing && !self.updating && notification.object == [self activeWindow]) {
        if ([self activeWindow].inLiveResize || ([NSEvent pressedMouseButtons] & 1) != 0) {
            [self rememberWindowFrame];
            FCEmit([self event:@"frame"]);
        } else {
            // Content loading can resize Quick Look after reloadData returns.
            dispatch_async(dispatch_get_main_queue(), ^{
                [self restoreWindowFrame];
            });
        }
    }
}
- (void)windowDidMove:(NSNotification *)notification {
    [self windowFrameChanged:notification];
}
- (void)windowDidResize:(NSNotification *)notification {
    [self windowFrameChanged:notification];
}
- (void)checkVisibility:(NSTimer *)timer {
    // Also repair later Quick Look changes without changing keyboard focus.
    [self keepPreviewOnTop];
    [self restoreWindowFrame];
    BOOL visible = self.panel.isVisible || self.playerWindow.isVisible;
    if (self.shown && !self.closing && !visible)
        [self closePreview];
}
- (void)request:(NSDictionary *)message {
    if (self.closing)
        return;
    self.requestID = [message[@"id"] unsignedLongLongValue];
    if ([message[@"type"] isEqualToString:@"close"]) {
        [self closePreview];
        return;
    }
    NSString *path = message[@"path"];
    NSURL *rawURL = nil;
    if ([message[@"path_bytes"] isKindOfClass:[NSString class]]) {
        NSData *raw = [[[NSData alloc] initWithBase64EncodedString:message[@"path_bytes"] options:0] autorelease];
        if (raw.length && !memchr(raw.bytes, 0, raw.length)) {
            NSMutableData *terminated = [NSMutableData dataWithData:raw];
            [terminated appendBytes:"\0" length:1];
            rawURL = [NSURL fileURLWithFileSystemRepresentation:terminated.bytes isDirectory:NO relativeToURL:nil];
        }
    }
    if (![message[@"type"] isEqualToString:@"show"] || (!rawURL && ![path isKindOfClass:[NSString class]]))
        return;
    if (self.shown && !self.updating)
        [self restoreWindowFrame];
    if (!self.hasWindowFrame && [message[@"frame"] isKindOfClass:[NSDictionary class]]) {
        NSDictionary *frame = message[@"frame"];
        NSRect rect = NSMakeRect([frame[@"x"] doubleValue], [frame[@"y"] doubleValue],
                                 [frame[@"width"] doubleValue], [frame[@"height"] doubleValue]);
        if (isfinite(rect.origin.x) && isfinite(rect.origin.y) && isfinite(rect.size.width) &&
            isfinite(rect.size.height) && rect.size.width > 0 && rect.size.height > 0) {
            self.windowFrame = rect;
            self.hasWindowFrame = YES;
        }
    }
    self.url = rawURL ?: [NSURL fileURLWithPath:path];
    self.mode = [message[@"mode"] isEqualToString:@"player"] ? @"player" : @"quicklook";
    BOOL activate = !self.shown;
    BOOL hadKeyWindow = self.panel.isKeyWindow || self.playerWindow.isKeyWindow;
    self.updating = YES;
    @try {
        if ([self.mode isEqualToString:@"player"]) {
            [self.panel orderOut:nil];
            if (!self.playerWindow) {
                self.playerWindow = [[[NSWindow alloc]
                    initWithContentRect:NSMakeRect(0, 0, 900, 560)
                              styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                                        NSWindowStyleMaskResizable
                                backing:NSBackingStoreBuffered
                                  defer:NO] autorelease];
                self.playerWindow.releasedWhenClosed = NO;
                self.playerWindow.delegate = self;
                self.playerView =
                    [[[AVPlayerView alloc] initWithFrame:self.playerWindow.contentView.bounds] autorelease];
                self.playerView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
                self.playerView.controlsStyle = AVPlayerViewControlsStyleFloating;
                self.playerWindow.contentView = self.playerView;
                [self.playerWindow center];
            }
            [self.playerView.player pause];
            self.playerView.player = [AVPlayer playerWithURL:self.url];
            self.playerWindow.title = self.url.lastPathComponent;
            FCKeepPreviewOnTop(self.playerWindow);
            if (!self.playerWindow.isVisible) {
                if (activate || hadKeyWindow)
                    [self.playerWindow makeKeyAndOrderFront:nil];
                else
                    [self.playerWindow orderFront:nil];
            }
        } else {
            [self.playerWindow orderOut:nil];
            [self.playerView.player pause];
            self.panel = [QLPreviewPanel sharedPreviewPanel];
            FCKeepPreviewOnTop(self.panel);
            if (!self.panel.isVisible) {
                if (activate || hadKeyWindow)
                    [self.panel makeKeyAndOrderFront:nil];
                else
                    [self.panel orderFront:nil];
            }
            [self.panel updateController];
            if (self.panel.currentController != NSApp) {
                @throw [NSException exceptionWithName:@"PreviewControl"
                                               reason:@"无法取得系统预览面板控制权"
                                             userInfo:nil];
            }
            [self.panel reloadData];
            self.panel.currentPreviewItemIndex = 0;
            [self.panel refreshCurrentPreviewItem];
            FCKeepPreviewOnTop(self.panel);
        }
        NSWindow *window = [self activeWindow];
        if ([self.mode isEqualToString:@"player"]) {
            if (!self.defaultPlayerFrame)
                self.defaultPlayerFrame = [NSValue valueWithRect:window.frame];
        } else if (!self.defaultQuickLookFrame) {
            self.defaultQuickLookFrame = [NSValue valueWithRect:window.frame];
        }
        if (self.hasWindowFrame) {
            [window setFrame:[window constrainFrameRect:self.windowFrame
                                               toScreen:FCScreenForFrame(self.windowFrame)]
                     display:YES];
        }
        [self rememberWindowFrame];
        self.shown = YES;
        if (activate)
            [NSApp activateIgnoringOtherApps:YES];
        FCEmit([self event:@"ready"]);
    } @catch (NSException *exception) {
        NSMutableDictionary *error = [[self event:@"error"] mutableCopy];
        error[@"message"] = exception.reason ?: @"系统预览异常";
        FCEmit(error);
        [error release];
        if ([self isVideo] && ![self.mode isEqualToString:@"player"]) {
            NSMutableDictionary *fallback = [message mutableCopy];
            fallback[@"mode"] = @"player";
            [self request:fallback];
            [fallback release];
        }
    } @finally {
        self.updating = NO;
    }
}
- (NSInteger)numberOfPreviewItemsInPreviewPanel:(QLPreviewPanel *)panel {
    return self.url ? 1 : 0;
}
- (BOOL)isVideo {
    return [@[ @"mov", @"mp4", @"m4v", @"avi", @"mkv", @"webm" ]
        containsObject:self.url.pathExtension.lowercaseString];
}
- (id<QLPreviewItem>)previewPanel:(QLPreviewPanel *)panel previewItemAtIndex:(NSInteger)index {
    return self.url;
}
- (BOOL)previewPanel:(QLPreviewPanel *)panel handleEvent:(NSEvent *)event {
    return [self handleKey:event];
}
- (NSRect)previewPanel:(QLPreviewPanel *)panel sourceFrameOnScreenForPreviewItem:(id<QLPreviewItem>)item {
    // A TUI does not expose a trustworthy screen rectangle for its file row.
    // NSZeroRect requests the system fade instead of inventing a zoom origin.
    return NSZeroRect;
}
- (BOOL)handleKey:(NSEvent *)event {
    if (self.closing || !self.shown)
        return NO;
    NSEventModifierFlags modifiers =
        event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagControl |
                               NSEventModifierFlagOption | NSEventModifierFlagShift);
    if (event.keyCode == 49) {
        if (event.type == NSEventTypeKeyUp && self.spaceHeld) {
            self.spaceHeld = NO;
            return YES;
        }
        if (event.type == NSEventTypeKeyDown && modifiers == 0) {
            if (!event.isARepeat) {
                self.spaceHeld = YES;
                [self sendListKey:@"space"];
            }
            return YES;
        }
    }
    if (event.type != NSEventTypeKeyDown)
        return NO;
    if ((modifiers == NSEventModifierFlagCommand && (event.keyCode == 13 || event.keyCode == 12)) ||
        (modifiers == 0 && (event.keyCode == 53 || event.keyCode == 35 || event.keyCode == 12))) {
        [self closePreview];
        return YES;
    }
    NSString *key = FCListKey(event);
    if (key) {
        NSString *selectingKey = FCSelectingKey(key);
        if (self.spaceHeld && selectingKey) {
            key = selectingKey;
        }
        // Hold-to-repeat is useful for navigation, but must never repeatedly
        // delete files or keep toggling selection after a single key press.
        BOOL navigation =
            selectingKey != nil || [@[
                @"h", @"j", @"k", @"l", @"up", @"down", @"left", @"right", @"pgup", @"pgdown", @"home", @"end", @"g", @"G"
            ] containsObject:key];
        if (event.isARepeat && !navigation)
            return YES;
        [self sendListKey:key];
        return YES;
    }
    if (modifiers != 0)
        return NO;
    if (event.keyCode == 9 && [self isVideo]) {
        [self request:@{
            @"type" : @"show",
            @"id" : @(self.requestID),
            @"path" : self.url.path,
            @"path_bytes" : [[NSData dataWithBytes:self.url.fileSystemRepresentation length:strlen(self.url.fileSystemRepresentation)] base64EncodedStringWithOptions:0],
            @"mode" : @"player"
        }];
        return YES;
    }
    return NO;
}
- (void)sendListKey:(NSString *)key {
    NSMutableDictionary *message = [[self event:@"key"] mutableCopy];
    message[@"key"] = key;
    FCEmit(message);
    [message release];
}
- (void)windowWillClose:(NSNotification *)notification {
    [self closePreview];
}
- (void)closePreview {
    if (self.closing)
        return;
    [self restoreWindowFrame];
    self.closing = YES;
    [self.playerView.player pause];
    [self.panel orderOut:nil];
    [self.playerWindow orderOut:nil];
    FCEmit([self event:@"closed"]);
    [NSApp terminate:nil];
}
- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)application {
    return YES;
}
@end

int FCPreviewRun(void) {
    @autoreleasepool {
        FCPreviewApplication *application = [FCPreviewApplication sharedApplication];
        [application setActivationPolicy:NSApplicationActivationPolicyAccessory];
        FCController = [[FCPreviewController alloc] init];
        application.delegate = FCController;
        [application run];
    }
    return 0;
}

void FCPreviewRequest(const char *json) {
    NSString *value = [[NSString alloc] initWithUTF8String:json];
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            NSData *data = [value dataUsingEncoding:NSUTF8StringEncoding];
            NSDictionary *message = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
            if ([message isKindOfClass:[NSDictionary class]])
                [FCController request:message];
            [value release];
        }
    });
}

void FCPreviewStop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [FCController closePreview];
    });
}
