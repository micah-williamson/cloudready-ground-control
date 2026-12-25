#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

#include "_cgo_export.h"
#include "webkit_darwin.h"

// A panel can have the keyboard while another program is in front, as a menu of the menu bar does.
@interface OutpostPanel : NSPanel
@end

@implementation OutpostPanel
- (BOOL)canBecomeKeyWindow {
  return YES; // also without a frame
}

// These are in the menu "Edit" of other programs, and Outpost has no menu.
- (BOOL)performKeyEquivalent:(NSEvent *)event {
  NSEventModifierFlags held = event.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask & ~NSEventModifierFlagCapsLock;
  if (held == NSEventModifierFlagCommand) {
    NSString *key = event.charactersIgnoringModifiers.lowercaseString;
    SEL does = [key isEqualToString:@"c"] ? @selector(copy:)
             : [key isEqualToString:@"v"] ? @selector(paste:)
             : [key isEqualToString:@"x"] ? @selector(cut:)
             : [key isEqualToString:@"a"] ? @selector(selectAll:)
                                          : NULL;
    if (does && [NSApp sendAction:does to:nil from:self]) {
      return YES;
    }
  }
  return [super performKeyEquivalent:event];
}
@end

@interface OutpostWindow : NSObject <WKNavigationDelegate, WKScriptMessageHandler, NSWindowDelegate>
@end

@implementation OutpostWindow {
@public
  OutpostPanel *panel;
  WKWebView *page;
  id presses; // hears of presses in other programs while the window is open
  BOOL loaded; // the page itself, which is the only thing that is ever loaded
}

- (instancetype)initWithPage:(NSString *)html {
  self = [super init];
  NSRect size = NSMakeRect(0, 0, 400, 400);
  // It never brings Outpost to the front. This can't be changed later, so it is the same with and without a frame.
  panel = [[OutpostPanel alloc] initWithContentRect:size
                                          styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                            backing:NSBackingStoreBuffered
                                              defer:NO];
  panel.releasedWhenClosed = NO;
  panel.hidesOnDeactivate = NO; // Outpost is never the active program
  panel.title = @"CloudReady Outpost";
  panel.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace | NSWindowCollectionBehaviorFullScreenAuxiliary;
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
  [page loadHTMLString:html baseURL:nil];
  return self;
}

- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
  if ([message.body isKindOfClass:[NSString class]]) {
    outpostSaid((char *)[(NSString *)message.body UTF8String]);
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
  outpostHappened(windowFailed);
}

- (void)windowDidResignKey:(NSNotification *)notification {
  outpostHappened(windowLeft);
}

- (BOOL)windowShouldClose:(NSWindow *)window {
  outpostHappened(windowClose);
  return NO; // it is hidden instead
}

- (void)screensChanged:(NSNotification *)notification {
  outpostHappened(windowMoved);
}

- (void)hear:(BOOL)on {
  if (presses) {
    [NSEvent removeMonitor:presses];
    presses = nil;
  }
  if (on) {
    presses = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown
                                                     handler:^(NSEvent *event) {
                                                       outpostHappened(windowLeft);
                                                     }];
  }
}
@end

static OutpostWindow *window;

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

void windowMake(const char *html) {
  // A program that isn't in a bundle can have an icon, but no window that gets the keyboard, before it says what it is: one without a place in the Dock
  [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
  window = [[OutpostWindow alloc] initWithPage:[NSString stringWithUTF8String:html]];
}

void windowRun(const char *script) {
  [window->page evaluateJavaScript:[NSString stringWithUTF8String:script] completionHandler:nil];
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

void windowPlace(int x, int y, int w, int h) {
  [window->panel setFrame:NSMakeRect(x, height() - y - h, w, h) display:YES];
}

void windowShow(bool atIcon, bool front) {
  OutpostPanel *panel = window->panel;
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

void windowStyle(bool framed) {
  NSWindowStyleMask frame = framed ? NSWindowStyleMaskTitled | NSWindowStyleMaskClosable : NSWindowStyleMaskBorderless;
  window->panel.styleMask = frame | NSWindowStyleMaskNonactivatingPanel;
  window->panel.hasShadow = YES;
}

void windowHide(void) {
  [window hear:NO];
  [window->panel orderOut:nil];
}

void windowEnd(void) {
  if (!window) {
    return;
  }
  windowHide();
  [[NSNotificationCenter defaultCenter] removeObserver:window];
  [window->page.configuration.userContentController removeScriptMessageHandlerForName:@"outpost"]; // it holds the window
  window->page.navigationDelegate = nil;
  [window->page stopLoading];
  window->panel.delegate = nil;
  window->panel.contentView = nil;
  [window->panel close];
  OutpostWindow *last = window;
  window = nil;
  dispatch_async(dispatch_get_main_queue(), ^{
    (void)last; // it goes only now, because one of its own functions can have called this
  });
}
