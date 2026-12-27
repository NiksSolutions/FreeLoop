// Loads a page in a WebKit view set up as the app's is, with no dialogs, runs a scenario
// in it and prints its results. Exits 1 if a step failed, 2 if it could not run.
import Cocoa
import WebKit

// Like Wails' delegate, this one implements no JavaScript dialogs.
final class UI: NSObject, WKUIDelegate {}

// Key without the app being active, so real mouse events reach the page and the user's
// focus stays where it is.
final class KeyWindow: NSWindow {
  override var canBecomeKey: Bool { true }
}

// Takes a click even with the app not active, which it often is not while a check runs in
// the background: a view in an inactive window drops mouse events without a word.
final class CheckedWebView: WKWebView {
  override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}

// Real mouse events, for what the page's own synthetic ones cannot do, such as changing a
// selection: the scenario sends [x, y, clicks], [x, y, 1, toX, toY] for a drag, [x, y, -1]
// for a right click, or [x, y, -2] for a middle click.
final class Mouse: NSObject, WKScriptMessageHandlerWithReply {
  func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage, replyHandler: @escaping (Any?, String?) -> Void) {
    guard let a = message.body as? [Double], a.count >= 3 else { return replyHandler(nil, "bad mouse message") }
    Task { @MainActor in
      window.makeKeyAndOrderFront(nil)
      window.makeFirstResponder(web)
      let point = { (x: Double, y: Double) in NSPoint(x: x, y: web.frame.height - y) }
      func send(_ type: NSEvent.EventType, _ p: NSPoint, _ clicks: Int) async {
        var event = NSEvent.mouseEvent(with: type, location: p, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber, context: nil, eventNumber: 1, clickCount: clicks, pressure: 1)!
        // A real middle button is button 2, which this leaves at 0: WebKit then calls it
        // the left one.
        if type == .otherMouseDown || type == .otherMouseUp, let real = event.cgEvent?.copy() {
          real.setIntegerValueField(.mouseEventButtonNumber, value: 2)
          event = NSEvent(cgEvent: real) ?? event
        }
        window.sendEvent(event)
        try? await Task.sleep(nanoseconds: 40_000_000)
      }
      let from = point(a[0], a[1])
      if a[2] < 0 {
        let middle = a[2] == -2
        await send(middle ? .otherMouseDown : .rightMouseDown, from, 1)
        await send(middle ? .otherMouseUp : .rightMouseUp, from, 1)
        return replyHandler(true, nil)
      }
      for click in 1...Int(a[2]) {
        await send(.leftMouseDown, from, click)
        if a.count == 5 {
          let to = point(a[3], a[4])
          await send(.leftMouseDragged, NSPoint(x: (from.x + to.x) / 2, y: (from.y + to.y) / 2), click)
          await send(.leftMouseDragged, to, click)
          await send(.leftMouseUp, to, click)
        } else {
          await send(.leftMouseUp, from, click)
        }
      }
      replyHandler(true, nil)
    }
  }
}

// A link dropped on the page from another app: the scenario sends [x, y, address]. AppKit's
// own drag follows the real mouse, so the view is handed the drop as AppKit hands it one,
// with the link on a pasteboard of its own.
final class Drop: NSObject, WKScriptMessageHandlerWithReply {
  func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage, replyHandler: @escaping (Any?, String?) -> Void) {
    guard let a = message.body as? [Any], a.count == 3, let x = a[0] as? Double, let y = a[1] as? Double,
      let address = a[2] as? String, let link = URL(string: address)
    else { return replyHandler(nil, "bad drop message") }
    Task { @MainActor in
      let board = NSPasteboard(name: NSPasteboard.Name("freeloop-appcheck-drop-\(ProcessInfo.processInfo.processIdentifier)"))
      board.clearContents()
      board.writeObjects([link as NSURL])
      let info = Dropped(board: board, at: NSPoint(x: x, y: web.frame.height - y))
      _ = web.draggingEntered(info)
      for _ in 0..<3 {
        _ = web.draggingUpdated(info)
        try? await Task.sleep(nanoseconds: 100_000_000)
      }
      if web.prepareForDragOperation(info) {
        _ = web.performDragOperation(info)
      }
      web.concludeDragOperation(info)
      board.releaseGlobally()
      replyHandler(true, nil)
    }
  }
}

// What AppKit tells a view about a drop from another app.
final class Dropped: NSObject, NSDraggingInfo {
  let board: NSPasteboard
  let at: NSPoint
  init(board: NSPasteboard, at: NSPoint) {
    self.board = board
    self.at = at
  }
  var draggingDestinationWindow: NSWindow? { window }
  var draggingSourceOperationMask: NSDragOperation { [.copy, .link, .generic] }
  var draggingLocation: NSPoint { at }
  var draggedImageLocation: NSPoint { at }
  var draggedImage: NSImage? { nil }
  var draggingPasteboard: NSPasteboard { board }
  var draggingSource: Any? { nil }
  var draggingSequenceNumber: Int { 1 }
  func slideDraggedImage(to screenPoint: NSPoint) {}
  override func namesOfPromisedFilesDropped(atDestination dropDestination: URL) -> [String]? { nil }
  var draggingFormation: NSDraggingFormation = .default
  var animatesToDestination = false
  var numberOfValidItemsForDrop = 1
  func enumerateDraggingItems(options enumOpts: NSDraggingItemEnumerationOptions = [], for view: NSView?, classes classArray: [AnyClass], searchOptions: [NSPasteboard.ReadingOptionKey: Any] = [:], using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void) {}
  var springLoadingHighlight: NSSpringLoadingHighlight { .none }
  func resetSpringLoading() {}
}

// A new size for the window, as a phone's keyboard shrinks what the page can show: the
// scenario sends [width, height].
final class Resize: NSObject, WKScriptMessageHandlerWithReply {
  func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage, replyHandler: @escaping (Any?, String?) -> Void) {
    guard let a = message.body as? [Double], a.count == 2 else { return replyHandler(nil, "bad resize message") }
    Task { @MainActor in
      window.setContentSize(NSSize(width: a[0], height: a[1]))
      web.frame = window.contentView!.bounds
      replyHandler(true, nil)
    }
  }
}

// A picture of the window, for a check that failed: on a machine no one watches, such as
// CI, it shows what the page looked like. The scenario sends a name; the picture goes to
// $APPCHECK_SHOTS, numbered, when that is set.
final class Snap: NSObject, WKScriptMessageHandlerWithReply {
  var count = 0
  func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage, replyHandler: @escaping (Any?, String?) -> Void) {
    guard let dir = ProcessInfo.processInfo.environment["APPCHECK_SHOTS"], !dir.isEmpty else { return replyHandler(false, nil) }
    let name = String((message.body as? String ?? "check").map { $0.isLetter || $0.isNumber ? $0 : "-" }.prefix(60))
    count += 1
    let file = URL(fileURLWithPath: dir).appendingPathComponent(String(format: "%02d-%@.png", count, name))
    Task { @MainActor in
      web.takeSnapshot(with: nil) { image, _ in
        if let tiff = image?.tiffRepresentation, let rep = NSBitmapImageRep(data: tiff), let png = rep.representation(using: .png, properties: [:]) {
          try? png.write(to: file)
        }
        replyHandler(true, nil)
      }
    }
  }
}

// A screenshot for the help pages (GUI-047, scripts/helpshots.sh): the scenario sends
// {name, rect: [x, y, width, height]} in page points, and the part of the window in rect
// goes to $HELPSHOTS_DIR/<name>.png, at most 680 points wide, as a help page shows it,
// at the screen's scale.
final class Shot: NSObject, WKScriptMessageHandlerWithReply {
  func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage, replyHandler: @escaping (Any?, String?) -> Void) {
    guard let dir = ProcessInfo.processInfo.environment["HELPSHOTS_DIR"], !dir.isEmpty,
      let body = message.body as? [String: Any], let name = body["name"] as? String,
      name.allSatisfy({ $0.isLowercase || $0.isNumber || $0 == "-" }), !name.isEmpty,
      let r = body["rect"] as? [Double], r.count == 4
    else { return replyHandler(nil, "bad shot message") }
    let file = URL(fileURLWithPath: dir).appendingPathComponent(name + ".png")
    Task { @MainActor in
      let config = WKSnapshotConfiguration()
      config.rect = CGRect(x: r[0], y: r[1], width: r[2], height: r[3])
      config.snapshotWidth = NSNumber(value: min(r[2], 680))
      web.takeSnapshot(with: config) { image, error in
        guard let tiff = image?.tiffRepresentation, let rep = NSBitmapImageRep(data: tiff), let png = rep.representation(using: .png, properties: [:]) else {
          return replyHandler(nil, "no picture: \(error?.localizedDescription ?? "")")
        }
        do {
          try png.write(to: file)
          replyHandler(true, nil)
        } catch {
          replyHandler(nil, "\(error)")
        }
      }
    }
  }
}

// report prints the scenario's results, one line each, and says whether one failed.
@discardableResult
func report(_ lines: [[String: Any]]) -> Bool {
  var failed = false
  for line in lines {
    let ok = line["ok"] as? Bool ?? false
    failed = failed || !ok
    let detail = line["detail"] as? String ?? ""
    print("\(ok ? "ok  " : "FAIL")  \(line["name"] ?? "")\(ok && (detail.isEmpty || !(line["name"] as? String ?? "").hasPrefix("DIAGNOSIS")) ? "" : ": \(detail)")")
  }
  return failed
}

final class Driver: NSObject, WKNavigationDelegate {
  let scenario: String
  init(scenario: String) { self.scenario = scenario }

  func webView(_ web: WKWebView, didFinish navigation: WKNavigation!) {
    Task { @MainActor in
      do {
        let result = try await web.callAsyncJavaScript(scenario, contentWorld: .page)
        let lines = (result as? [[String: Any]]) ?? []
        let failed = report(lines)
        exit(lines.isEmpty ? 2 : failed ? 1 : 0)
      } catch {
        print("the scenario did not run: \(error)")
        exit(2)
      }
    }
  }

  func webView(_ web: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
    print("the page did not load: \(error)")
    exit(2)
  }
}

let args = CommandLine.arguments
guard args.count == 3, let url = URL(string: args[1]), let scenario = try? String(contentsOfFile: args[2], encoding: .utf8) else {
  print("usage: drive <url> <scenario.js>")
  exit(2)
}
let app = NSApplication.shared
// No App Nap: on a machine no one watches, such as CI, macOS may otherwise throttle this
// process's timers and the page's with them, which reads as a step that stalls (opening
// a session took over 30 s in about one CI run in four; it never did here).
let busy = ProcessInfo.processInfo.beginActivity(options: [.userInitiated, .latencyCritical], reason: "running the app check")
// APPCHECK_HEIGHT runs it in a shorter window, as a laptop's half screen is, and
// APPCHECK_WIDTH in a narrower one, as a phone's is.
let height = Double(ProcessInfo.processInfo.environment["APPCHECK_HEIGHT"] ?? "") ?? 720
let width = Double(ProcessInfo.processInfo.environment["APPCHECK_WIDTH"] ?? "") ?? 1400
let window = KeyWindow(contentRect: NSRect(x: 0, y: 0, width: width, height: height), styleMask: [.borderless], backing: .buffered, defer: false)
let mouse = Mouse()
let configuration = WKWebViewConfiguration()
// Storage of its own, for this run only: the window's storage outlived a run, so a check
// that failed with the sidebar dragged wide left it wide for every step of the next run.
configuration.websiteDataStore = .nonPersistent()
configuration.userContentController.addScriptMessageHandler(mouse, contentWorld: .page, name: "mouse")
let snap = Snap()
configuration.userContentController.addScriptMessageHandler(snap, contentWorld: .page, name: "snap")
let shot = Shot()
configuration.userContentController.addScriptMessageHandler(shot, contentWorld: .page, name: "shot")
let resize = Resize()
configuration.userContentController.addScriptMessageHandler(resize, contentWorld: .page, name: "resize")
let drop = Drop()
configuration.userContentController.addScriptMessageHandler(drop, contentWorld: .page, name: "drop")
// APPCHECK_INIT names a script run before the page's own, such as one putting a paired
// phone's key in the page's storage.
if let path = ProcessInfo.processInfo.environment["APPCHECK_INIT"], !path.isEmpty, let source = try? String(contentsOfFile: path, encoding: .utf8) {
  configuration.userContentController.addUserScript(WKUserScript(source: source, injectionTime: .atDocumentStart, forMainFrameOnly: true))
}
let web = CheckedWebView(frame: window.contentView!.bounds, configuration: configuration)
// Covered by another window the page counts as hidden, and WebKit holds back what comes with
// drawing it, a resize among them, until it is seen again: the phone app then looked as if it
// had not followed the keyboard (two runs in eight on 2026-12-27). The check goes on behind
// other windows, so its page counts as seen whatever covers it.
if web.responds(to: Selector(("_setWindowOcclusionDetectionEnabled:"))) {
  web.setValue(false, forKey: "windowOcclusionDetectionEnabled")
}
window.contentView!.addSubview(web)
window.makeKeyAndOrderFront(nil)
let ui = UI()
let driver = Driver(scenario: scenario)
web.uiDelegate = ui
web.navigationDelegate = driver
web.load(URLRequest(url: url))
// The whole scenario's time, which the workflow's AFK run (WFL-005) made longer. It ends a
// run that hangs; a busy machine's run takes longer, and waits rather than fails.
let deadline = Double(ProcessInfo.processInfo.environment["APPCHECK_DEADLINE"] ?? "") ?? 600
DispatchQueue.main.asyncAfter(deadline: .now() + deadline) {
  // What ran so far, and the step it stopped in (lib.js keeps both in the page), for
  // a run no one watched; a page that does not answer still ends the run.
  web.evaluateJavaScript("JSON.stringify(window.__appcheck ?? null)") { value, _ in
    guard let text = value as? String, let data = text.data(using: .utf8),
      let so = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
    else {
      print("the scenario took too long")
      exit(2)
    }
    report(so["results"] as? [[String: Any]] ?? [])
    print("the scenario took too long, in the step \"\(so["step"] as? String ?? "")\"")
    exit(2)
  }
  DispatchQueue.main.asyncAfter(deadline: .now() + 10) {
    print("the scenario took too long, and the page did not say how far it got")
    exit(2)
  }
}
app.run()
