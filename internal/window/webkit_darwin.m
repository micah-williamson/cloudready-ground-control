#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

#include "_cgo_export.h"
#include "webkit_darwin.h"

// These are in the menus "Edit" and "Window" of other programs, and Outpost has no menu.
static BOOL does(NSWindow *window, NSEvent *event) {
  NSEventModifierFlags held = event.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask & ~NSEventModifierFlagCapsLock;
  if (held == NSEventModifierFlagCommand) {
    NSString *key = event.charactersIgnoringModifiers.lowercaseString;
    BOOL apart = (window.styleMask & NSWindowStyleMaskMiniaturizable) != 0; // the settings
    if (apart && [key isEqualToString:@"q"]) {
      outpostHappened(windowApart, windowQuit);
      return YES;
    }
    SEL does = [key isEqualToString:@"c"] ? @selector(copy:)
             : [key isEqualToString:@"v"] ? @selector(paste:)
             : [key isEqualToString:@"x"] ? @selector(cut:)
             : [key isEqualToString:@"a"] ? @selector(selectAll:)
             : !apart                         ? NULL
             : [key isEqualToString:@"w"] ? @selector(performClose:)
             : [key isEqualToString:@"m"] ? @selector(performMiniaturize:)
                                          : NULL;
    return does && [NSApp sendAction:does to:nil from:window];
  }
  return NO;
}

// The small one. A panel can have the keyboard while another program is in front, as a menu of the menu bar does.
@interface OutpostPanel : NSPanel
@end

@implementation OutpostPanel
- (BOOL)canBecomeKeyWindow {
  return YES; // also without a frame
}

- (BOOL)performKeyEquivalent:(NSEvent *)event {
  return does(self, event) || [super performKeyEquivalent:event];
}
@end

// That of the settings, which is one like those of all other programs.
@interface OutpostApart : NSWindow
@end

@implementation OutpostApart
- (BOOL)performKeyEquivalent:(NSEvent *)event {
  return does(self, event) || [super performKeyEquivalent:event];
}
@end

static NSMutableString *noted;
static void note(NSString *what, NSWindow *w) {
  if (!noted) noted = [NSMutableString string];
  [noted appendFormat:@"%.0f %@ v%d m%d k%d a%d p%ld; ", fmod(NSProcessInfo.processInfo.systemUptime * 1000, 1000000), what, w.visible, w.miniaturized, w.keyWindow, NSApp.active, (long)NSApp.activationPolicy];
}
const char *windowNoted(void) {
  static char text[8000];
  strlcpy(text, noted.UTF8String ?: "", sizeof text);
  [noted setString:@""];
  return text;
}

static const NSWindowStyleMask framedApart = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;

@class OutpostWindow;
static OutpostWindow *windows[2];

@interface OutpostWindow : NSObject <WKNavigationDelegate, WKScriptMessageHandler, NSWindowDelegate>
@end

@implementation OutpostWindow {
@public
  int which;
  NSWindow *panel;
  WKWebView *page;
  id presses; // hears of presses in other programs while the window is open
  BOOL loaded; // the page itself, which is the only thing that is ever loaded
  BOOL hidden; // nobody should see it now
}

- (instancetype)initWithPage:(NSString *)html of:(int)number title:(NSString *)title least:(NSSize)least {
  self = [super init];
  which = number;
  NSRect size = NSMakeRect(0, 0, 400, 400);
  if (which == windowApart) {
    panel = [[OutpostApart alloc] initWithContentRect:size styleMask:framedApart backing:NSBackingStoreBuffered defer:NO];
    panel.contentMinSize = least;
    // Never in full screen: one that is hidden there leaves a black screen
    panel.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace | NSWindowCollectionBehaviorFullScreenNone;
  } else {
    // It never brings Outpost to the front. This can't be changed later, so it is the same with and without a frame.
    OutpostPanel *small = [[OutpostPanel alloc] initWithContentRect:size
                                                          styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                                            backing:NSBackingStoreBuffered
                                                              defer:NO];
    small.hidesOnDeactivate = NO; // it can be open while Outpost isn't the active program
    small.canHide = NO;           // macOS can hide a program that leaves the Dock, and a question can wait in this one while the settings close
    small.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace | NSWindowCollectionBehaviorFullScreenAuxiliary;
    panel = small;
  }
  panel.releasedWhenClosed = NO;
  panel.title = title;
  panel.delegate = self;

  WKWebViewConfiguration *configuration = [[WKWebViewConfiguration alloc] init];
  configuration.websiteDataStore = [WKWebsiteDataStore nonPersistentDataStore]; // it keeps nothing
  configuration.preferences.javaScriptCanOpenWindowsAutomatically = NO;
  if (@available(macOS 14.0, *)) {
    // While it is hidden it still gets each new state. It is only there for a few minutes then
    configuration.preferences.inactiveSchedulingPolicy = WKInactiveSchedulingPolicyNone;
  }
  [configuration.userContentController addScriptMessageHandler:self name:@"outpost"];
  page = [[WKWebView alloc] initWithFrame:size configuration:configuration];
  page.navigationDelegate = self;
  panel.contentView = page;

  [[NSNotificationCenter defaultCenter] addObserver:self
                                           selector:@selector(screensChanged:)
                                               name:NSApplicationDidChangeScreenParametersNotification
                                             object:nil];
  for (NSString *n in @[NSApplicationDidBecomeActiveNotification, NSApplicationDidResignActiveNotification, NSApplicationDidHideNotification, NSApplicationDidUnhideNotification])
    [[NSNotificationCenter defaultCenter] addObserver:self selector:@selector(active:) name:n object:nil];
  [page loadHTMLString:html baseURL:nil];
  return self;
}

- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
  if ([message.body isKindOfClass:[NSString class]]) {
    outpostSaid(which, (char *)[(NSString *)message.body UTF8String]);
  }
}

// After the page, nothing is ever loaded: no link, no form and nothing that was dropped on it. New windows don't open without a delegate for them.
- (void)webView:(WKWebView *)view
    decidePolicyForNavigationAction:(WKNavigationAction *)action
                    decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
  decide(loaded ? WKNavigationActionPolicyCancel : WKNavigationActionPolicyAllow);
  loaded = YES;
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)view {
  outpostHappened(which, windowFailed);
}

- (void)windowDidBecomeKey:(NSNotification *)n { if (which) note(@"key", panel); }
- (void)windowDidChangeOcclusionState:(NSNotification *)n { if (which) note(@"occl", panel); }
- (void)windowDidExpose:(NSNotification *)n { if (which) note(@"expose", panel); }
- (void)active:(NSNotification *)n { if (which) note(n.name, panel); }

- (void)windowDidResignKey:(NSNotification *)notification {
  if (which) note(@"unkey", panel);
  outpostHappened(which, windowLeft);
}

- (BOOL)windowShouldClose:(NSWindow *)window {
  outpostHappened(which, windowClose);
  return NO; // it is hidden instead
}

// One that is hidden on its way out of the Dock or into it can be there again when it arrives.
- (void)windowDidDeminiaturize:(NSNotification *)notification {
  note(@"didDemini", panel);
  if (hidden) {
    [panel orderOut:nil];
  }
}

- (void)windowDidMiniaturize:(NSNotification *)notification {
  note(@"didMini", panel);
  if (hidden) {
    [panel orderOut:nil];
  }
}

- (void)screensChanged:(NSNotification *)notification {
  outpostHappened(which, windowMoved);
}

- (void)hear:(BOOL)on {
  if (presses) {
    [NSEvent removeMonitor:presses];
    presses = nil;
  }
  if (on) {
    presses = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown
                                                     handler:^(NSEvent *event) {
                                                       outpostHappened(windowSmall, windowLeft);
                                                     }];
  }
}

@end

// While the settings are open, Outpost is in the Dock, and "Quit" there would end it at once, with all of its agents. So this is the same as "Quit Outpost" in
// the settings. When the person logs out or turns off the Mac, it ends as before.
@interface OutpostQuits : NSObject
@end

@implementation OutpostQuits
- (void)quit:(NSAppleEventDescriptor *)event with:(NSAppleEventDescriptor *)answer {
  if ([event attributeDescriptorForKeyword:kAEQuitReason] || !windows[windowApart]) {
    [NSApp terminate:nil];
  } else {
    outpostHappened(windowApart, windowQuit);
  }
}
@end

// AppKit counts from the bottom of the first screen, and Outpost from the top.
static CGFloat height(void) {
  return NSMaxY(NSScreen.screens.firstObject.frame);
}

void windowLater(uintptr_t what) {
  dispatch_async(dispatch_get_main_queue(), ^{
    outpostDo(what);
  });
}

bool windowOnMain(void) {
  return [NSThread isMainThread];
}

void windowMake(int which, const char *html, const char *title, const char *icon, int leastW, int leastH) {
  // A program that isn't in a bundle can have an icon, but no window that gets the keyboard, before it says what it is: one without a place in the Dock
  if (!windows[windowApart]) { // which can have it in the Dock now
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
  }
  windows[which] = [[OutpostWindow alloc] initWithPage:[NSString stringWithUTF8String:html]
                                                    of:which
                                                 title:[NSString stringWithUTF8String:title]
                                                 least:NSMakeSize(leastW, leastH)];
  if (which == windowApart) {
    NSImage *image = [[NSImage alloc] initWithContentsOfFile:[NSString stringWithUTF8String:icon]];
    if (image) {
      NSApp.applicationIconImage = image;
    }
    static OutpostQuits *quits; // it stays: macOS has nobody else for this any more
    if (!quits) {
      quits = [[OutpostQuits alloc] init];
      [[NSAppleEventManager sharedAppleEventManager] setEventHandler:quits
                                                         andSelector:@selector(quit:with:)
                                                       forEventClass:kCoreEventClass
                                                          andEventID:kAEQuitApplication];
    }
  }
}

void windowRun(int which, const char *script) {
  [windows[which]->page evaluateJavaScript:[NSString stringWithUTF8String:script] completionHandler:nil];
}

// The part of a screen without the menu bar and the Dock: the screen with this place, or the one where the person works.
void windowFree(bool given, int x, int y, int *free) {
  NSScreen *screen = NSScreen.mainScreen;
  for (NSScreen *one in NSScreen.screens) {
    if (given && NSMouseInRect(NSMakePoint(x, height() - y), one.frame, NO)) {
      screen = one;
    }
  }
  NSRect r = screen.visibleFrame;
  free[0] = (int)NSMinX(r);
  free[1] = (int)(height() - NSMaxY(r));
  free[2] = (int)NSWidth(r);
  free[3] = (int)NSHeight(r);
}

// How much larger the window is with a frame.
void windowFrame(int *w, int *h) {
  NSRect frame = [NSWindow frameRectForContentRect:NSMakeRect(0, 0, 400, 400) styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable];
  *w = (int)ceil(NSWidth(frame)) - 400;
  *h = (int)ceil(NSHeight(frame)) - 400;
}

void windowPlace(int which, int x, int y, int w, int h) {
  [windows[which]->panel setFrame:NSMakeRect(x, height() - y - h, w, h) display:YES];
}

void windowShow(int which, bool atIcon, bool front) {
  OutpostWindow *window = windows[which];
  NSWindow *panel = window->panel;
  window->hidden = NO;
  if (which == windowApart) { // in the Dock for as long as it is open
    [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
    [NSApp activateIgnoringOtherApps:YES];
    note(@"SHOW", panel);
    if (panel.miniaturized) {
      [panel deminiaturize:nil];
    }
    [panel makeKeyAndOrderFront:nil];
    [panel orderFrontRegardless]; // since macOS 14, a program can't always come to the front by itself
    [panel makeFirstResponder:window->page];
    return;
  }
  panel.level = atIcon ? NSPopUpMenuWindowLevel : NSNormalWindowLevel;
  if (!atIcon) {
    [panel orderFrontRegardless];
  }
  if (atIcon || front) { // a question that comes by itself must not get what someone types elsewhere
    [panel makeKeyAndOrderFront:nil];
    [panel makeFirstResponder:window->page];
  }
  [window hear:atIcon];
}

void windowStyle(int which, bool framed) {
  if (which == windowApart) {
    return; // it always has the same
  }
  NSWindow *panel = windows[which]->panel;
  NSWindowStyleMask frame = framed ? NSWindowStyleMaskTitled | NSWindowStyleMaskClosable : NSWindowStyleMaskBorderless;
  panel.styleMask = frame | NSWindowStyleMaskNonactivatingPanel;
  panel.hasShadow = YES;
}

void windowHide(int which) {
  [windows[which] hear:NO];
  windows[which]->hidden = YES;
  if (which) note(@"HIDE", windows[which]->panel);
  [windows[which]->panel orderOut:nil];
  if (which == windowApart) {
    note(@"out", windows[which]->panel);
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
    note(@"accessory", windows[which]->panel);
    OutpostWindow *window = windows[which];
    for (int ms = 50; ms <= 2000; ms *= 2) {
      dispatch_after(dispatch_time(DISPATCH_TIME_NOW, ms * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
        if (window->hidden && window->panel.visible) {
          note([NSString stringWithFormat:@"BACK%d", ms], window->panel);
          if (getenv("TRY") && !strcmp(getenv("TRY"), "again")) {
            [window->panel orderOut:nil];
            note(@"out again", window->panel);
          }
        }
      });
    }
  }
}

bool windowSeen(int which) {
  return windows[which]->panel.visible;
}

void windowMinimize(int which) {
  [windows[which]->panel miniaturize:nil];
}

void windowEnd(int which) {
  OutpostWindow *window = windows[which];
  if (!window) {
    return;
  }
  windowHide(which);
  [[NSNotificationCenter defaultCenter] removeObserver:window];
  [window->page.configuration.userContentController removeScriptMessageHandlerForName:@"outpost"]; // it holds the window
  window->page.navigationDelegate = nil;
  [window->page stopLoading];
  window->panel.delegate = nil;
  window->panel.contentView = nil;
  [window->panel close];
  windows[which] = nil;
  dispatch_async(dispatch_get_main_queue(), ^{
    (void)window; // it goes only now, because one of its own functions can have called this
  });
}
