#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

void menuPaused(void);
void menuQuits(void);
void macEnds(void);
void macSleeps(void);
void macWakes(void);

static void onMain(dispatch_block_t work) { dispatch_async(dispatch_get_main_queue(), work); }

@interface Relay : NSObject <NSApplicationDelegate, NSWindowDelegate, WKScriptMessageHandler, WKNavigationDelegate>
@property(strong) NSWindow *window;
@property(strong) WKWebView *web; // only while somebody can see it: it takes far more memory than all the rest
@property(strong) NSStatusItem *item;
@property(strong) NSMenuItem *says, *pause;
@property(strong) NSURL *link;
@property BOOL background, asked;
@property NSInteger away;
@end

static Relay *relay;
static volatile int shows; // read from other threads

@implementation Relay
- (void)applicationDidFinishLaunching:(NSNotification *)n {
  NSMenu *bar = [NSMenu new], *app = [NSMenu new], *edit = [NSMenu new];
  [app addItemWithTitle:@"Quit IdleRelay" action:@selector(quit:) keyEquivalent:@"q"].target = self;
  // Without this menu, copy and paste do not work with the keyboard.
  edit.title = @"Edit";
  [edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
  [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
  [edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
  [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
  for (NSMenu *m in @[ app, edit ]) { NSMenuItem *i = [NSMenuItem new]; i.submenu = m; [bar addItem:i]; }
  NSApp.mainMenu = bar;

  NSNotificationCenter *power = NSWorkspace.sharedWorkspace.notificationCenter;
  [power addObserver:self selector:@selector(sleeps:) name:NSWorkspaceWillSleepNotification object:nil];
  [power addObserver:self selector:@selector(wakes:) name:NSWorkspaceDidWakeNotification object:nil];

  self.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
  NSMenu *menu = [NSMenu new];
  menu.autoenablesItems = NO;
  self.says = [menu addItemWithTitle:@"Connecting ..." action:nil keyEquivalent:@""];
  self.says.enabled = NO;
  [menu addItem:NSMenuItem.separatorItem];
  [menu addItemWithTitle:@"Open IdleRelay" action:@selector(open:) keyEquivalent:@""].target = self;
  self.pause = [menu addItemWithTitle:@"Pause" action:@selector(pauses:) keyEquivalent:@""];
  self.pause.target = self;
  [menu addItemWithTitle:@"Quit" action:@selector(quit:) keyEquivalent:@""].target = self;
  self.item.menu = menu;
  self.item.button.title = @"Idle";
  if (self.background) [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
  else [self open:nil];
}
- (void)open:(id)sender {
  self.away++;
  if (!self.window) {
    self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 480, 740)
                                              styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
                                                backing:NSBackingStoreBuffered defer:NO];
    self.window.title = @"IdleRelay";
    self.window.releasedWhenClosed = NO;
    self.window.delegate = self;
    self.window.contentMinSize = NSMakeSize(380, 460);
    [self.window center];
  }
  if (!self.web) {
    WKWebViewConfiguration *how = [WKWebViewConfiguration new];
    how.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
    [how.userContentController addScriptMessageHandler:self name:@"relay"];
    self.web = [[WKWebView alloc] initWithFrame:NSZeroRect configuration:how];
    self.web.navigationDelegate = self;
    self.window.contentView = self.web;
    [self.web loadRequest:[NSURLRequest requestWithURL:self.link]];
  }
  [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
  [self.window makeKeyAndOrderFront:nil];
  shows = 1;
  [NSApp activateIgnoringOtherApps:YES];
}
- (void)hide {
  [self.window orderOut:nil];
  shows = 0;
  [self freeLater];
  [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory]; // only the icon in the menu bar is left
}
- (void)windowDidMiniaturize:(NSNotification *)n { shows = 0; [self freeLater]; }
- (void)windowDidDeminiaturize:(NSNotification *)n { [self open:nil]; }
// A quick look away should not cost anything, so it stays for a moment.
- (void)freeLater {
  NSInteger turn = ++self.away;
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 15 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
    if (turn != self.away || !self.web) return;
    [self.web.configuration.userContentController removeAllScriptMessageHandlers];
    self.web.navigationDelegate = nil;
    self.window.contentView = [NSView new];
    self.web = nil;
  });
}
// The red button. The page asks what the user wants, and when it does not answer, macOS asks.
- (BOOL)windowShouldClose:(NSWindow *)w {
  self.asked = NO;
  [self.web evaluateJavaScript:@"askToClose()" completionHandler:nil];
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 1500 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
    if (self.asked || !self.window.visible) return;
    NSAlert *a = [NSAlert new];
    a.messageText = @"Should IdleRelay go on running?";
    a.informativeText = @"Accounts that use this connection leave the game when you quit.";
    [a addButtonWithTitle:@"Keep in the menu bar"]; [a addButtonWithTitle:@"Quit"]; [a addButtonWithTitle:@"Cancel"];
    NSModalResponse r = [a runModal];
    if (r == NSAlertFirstButtonReturn) [self hide]; else if (r == NSAlertSecondButtonReturn) menuQuits();
  });
  return NO;
}
- (void)userContentController:(WKUserContentController *)c didReceiveScriptMessage:(WKScriptMessage *)m { self.asked = YES; }
- (void)webView:(WKWebView *)w decidePolicyForNavigationAction:(WKNavigationAction *)a decisionHandler:(void (^)(WKNavigationActionPolicy))answer {
  answer([a.request.URL.host isEqual:self.link.host] ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}
- (void)sleeps:(NSNotification *)n { macSleeps(); }
- (void)wakes:(NSNotification *)n { macWakes(); }
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)a { macEnds(); return NSTerminateNow; }
- (void)pauses:(id)s { menuPaused(); }
- (void)quit:(id)s { menuQuits(); }
- (BOOL)applicationShouldHandleReopen:(NSApplication *)a hasVisibleWindows:(BOOL)v { [self open:nil]; return YES; }
@end

void runApp(const char *link, int background) {
  @autoreleasepool {
    [NSApplication sharedApplication];
    relay = [Relay new];
    relay.link = [NSURL URLWithString:@(link)];
    relay.background = background;
    NSApp.delegate = relay;
    [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
    [NSApp run];
  }
}
void openWindow(void) { onMain(^{ [relay open:nil]; }); }
int windowShows(void) { return shows; }
void closeWindow(void) { onMain(^{ [relay hide]; }); }
void stopApp(void) {
  onMain(^{
    [NSApp stop:nil];
    // It only stops after one more event.
    [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil subtype:0 data1:0 data2:0] atStart:YES];
  });
}
void setMenu(const char *text, int kind, int paused, int ready) {
  NSString *says = @(text);
  onMain(^{
    relay.says.title = says;
    relay.pause.title = paused ? @"Resume" : @"Pause";
    relay.pause.hidden = !ready;
    relay.item.button.title = kind == 2 ? @"Idle ⏸" : kind == 1 ? @"Idle …" : @"Idle";
    relay.item.button.toolTip = [@"IdleRelay: " stringByAppendingString:says];
  });
}
void showProblem(const char *text) {
  @autoreleasepool {
    [NSApplication sharedApplication];
    NSAlert *a = [NSAlert new];
    a.messageText = @"IdleRelay";
    a.informativeText = @(text);
    [a runModal];
  }
}
