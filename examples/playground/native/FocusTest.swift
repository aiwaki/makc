import AppKit

@main
struct FocusTest {
    @MainActor
    static func main() {
        let app = NSApplication.shared
        let preview = Preview(events: [
            PreviewEvent(kind: "key", step: 1, name: "a", state: "down", x: nil, y: nil, delayMs: nil, delta: nil),
            PreviewEvent(kind: "pause", step: 2, name: nil, state: nil, x: nil, y: nil, delayMs: 1200, delta: nil),
            PreviewEvent(kind: "key", step: 3, name: "a", state: "up", x: nil, y: nil, delayMs: nil, delta: nil)
        ])
        app.delegate = preview
        app.setActivationPolicy(.regular)
        Task { @MainActor in await verify(app) }
        withExtendedLifetime(preview) { app.run() }
    }

    @MainActor
    static func verify(_ app: NSApplication) async {
        for _ in 0..<80 {
            if app.isActive && app.keyWindow?.title == "makc Native Preview" { break }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        guard app.isActive, let window = app.keyWindow,
              let content = window.contentView,
              let button = find(in: content, type: NSButton.self, matching: { $0.title == "Run in test window" }),
              let view = find(in: content, type: NSScrollView.self, matching: { $0.documentView is NSTextView }),
              let trace = view.documentView as? NSTextView else {
            fail("The preview was not active. Run in a logged-in macOS desktop session.")
        }
        button.performClick(nil)
        for _ in 0..<30 {
            if trace.string.contains("Pause 1200 ms") { break }
            try? await Task.sleep(nanoseconds: 20_000_000)
        }
        guard trace.string.contains("Step 01  key a down"), trace.string.contains("Pause 1200 ms") else {
            fail("The run did not reach the pause: \(trace.string)")
        }

        let second = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 240, height: 100),
                              styleMask: [.titled], backing: .buffered, defer: false)
        second.title = "Focus test"
        second.center()
        second.makeKeyAndOrderFront(nil)
        guard app.keyWindow === second else { fail("The second window did not take focus.") }
        let status = "Stopped: window lost focus"
        guard find(in: content, type: NSTextField.self, matching: { $0.stringValue == status }) != nil else {
            fail("Focus loss did not stop the replay immediately.")
        }
        try? await Task.sleep(nanoseconds: 1_300_000_000)
        guard trace.string.contains("Cleared held controls"), !trace.string.contains("Step 03") else {
            fail("Unexpected trace after focus loss: \(trace.string)")
        }
        print("PASS: focus loss stopped replay, cleared the held key, and skipped step 3.")
        exit(EXIT_SUCCESS)
    }

    @MainActor
    static func find<T: NSView>(in view: NSView, type: T.Type, matching: (T) -> Bool) -> T? {
        if let match = view as? T, matching(match) { return match }
        for child in view.subviews {
            if let match = find(in: child, type: type, matching: matching) { return match }
        }
        return nil
    }

    static func fail(_ message: String) -> Never {
        FileHandle.standardError.write(Data("FAIL: \(message)\n".utf8))
        exit(EXIT_FAILURE)
    }
}
