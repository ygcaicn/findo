// go:build darwin && cgo

#import "native_preview.h"
#import <AVFoundation/AVFoundation.h>
#import <AVKit/AVKit.h>
#import <Cocoa/Cocoa.h>
#import <Quartz/Quartz.h>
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
- (void)request:(NSDictionary *)message;
- (BOOL)handleKey:(NSEvent *)event;
- (void)closePreview;
- (BOOL)isVideo;
@end

static FCPreviewController *FCController;

static void FCKeepPreviewOnTop(NSWindow *window) {
    window.level = NSFloatingWindowLevel;
    window.hidesOnDeactivate = NO;
    if ([window isKindOfClass:[NSPanel class]])
        [(NSPanel *)window setFloatingPanel:YES];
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
    if (modifiers == NSEventModifierFlagShift && event.keyCode == 5)
        return @"G";
    if (modifiers != 0)
        return nil;
    switch (event.keyCode) {
    case 38:
        return @"j";
    case 40:
        return @"k";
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
    case 8:
        return @"c";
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

// QLPreviewPanel itself cannot be subclassed. Handle local key events in
// NSApplication before the media preview consumes Space or arrow keys.
@interface FCPreviewApplication : NSApplication
@end

@implementation FCPreviewApplication
- (void)sendEvent:(NSEvent *)event {
    if (event.type == NSEventTypeKeyDown && [FCController handleKey:event])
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
    return @{
        @"type" : type,
        @"id" : @(self.requestID),
        @"path" : self.url.path ?: @"",
        @"mode" : self.mode ?: @"quicklook",
        @"pid" : @(getpid())
    };
}
- (void)checkVisibility:(NSTimer *)timer {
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
    if (![message[@"type"] isEqualToString:@"show"] || ![path isKindOfClass:[NSString class]])
        return;
    self.url = [NSURL fileURLWithPath:path];
    self.mode = [message[@"mode"] isEqualToString:@"player"] ? @"player" : @"quicklook";
    BOOL activate = !self.shown;
    BOOL hadKeyWindow = self.panel.isKeyWindow || self.playerWindow.isKeyWindow;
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
    if (self.closing || !self.shown || event.type != NSEventTypeKeyDown)
        return NO;
    NSEventModifierFlags modifiers =
        event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagControl |
                               NSEventModifierFlagOption | NSEventModifierFlagShift);
    if ((modifiers == NSEventModifierFlagCommand && (event.keyCode == 13 || event.keyCode == 12)) ||
        (modifiers == 0 && (event.keyCode == 49 || event.keyCode == 53 || event.keyCode == 35))) {
        [self closePreview];
        return YES;
    }
    NSString *key = FCListKey(event);
    if (key) {
        // Hold-to-repeat is useful for navigation, but must never repeatedly
        // delete files or keep toggling selection after a single key press.
        BOOL navigation = [@[
            @"j", @"k", @"up", @"down", @"left", @"right", @"pgup", @"pgdown", @"home", @"end", @"g", @"G"
        ] containsObject:key];
        if (event.isARepeat && !navigation)
            return YES;
        NSMutableDictionary *message = [[self event:@"key"] mutableCopy];
        message[@"key"] = key;
        FCEmit(message);
        [message release];
        return YES;
    }
    if (modifiers != 0)
        return NO;
    if (event.keyCode == 9 && [self isVideo]) {
        [self request:@{
            @"type" : @"show",
            @"id" : @(self.requestID),
            @"path" : self.url.path,
            @"mode" : @"player"
        }];
        return YES;
    }
    return NO;
}
- (void)windowWillClose:(NSNotification *)notification {
    [self closePreview];
}
- (void)closePreview {
    if (self.closing)
        return;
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
