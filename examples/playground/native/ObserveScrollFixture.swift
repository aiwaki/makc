import AppKit

@MainActor
final class ScrollObservationFixture: NSObject, NSApplicationDelegate {
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 540, height: 300),
                                  styleMask: [.titled, .closable], backing: .buffered, defer: false)
    private let primary = NSScrollView(frame: NSRect(x: 16, y: 48, width: 246, height: 234))
    private let secondary = NSScrollView(frame: NSRect(x: 278, y: 48, width: 246, height: 234))
    private let status = NSTextField(labelWithString: "")
    private var timer: Timer?

    func applicationDidFinishLaunching(_ notification: Notification) {
        window.title = "makc Scroll Fixture"
        guard let content = window.contentView else { return }
        configure(primary, label: "Main pane", id: "makc.scroll.main")
        configure(secondary, label: "Second pane", id: "makc.scroll.second")
        content.addSubview(primary)
        content.addSubview(secondary)
        status.frame = NSRect(x: 16, y: 15, width: 508, height: 20)
        content.addSubview(status)
        refreshStatus()
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate()
        timer = Timer.scheduledTimer(withTimeInterval: 0.1, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.refreshStatus() }
        }
    }

    private func configure(_ scroll: NSScrollView, label: String, id: String) {
        scroll.borderType = .bezelBorder
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = false
        scroll.scrollerStyle = .legacy
        scroll.setAccessibilityLabel(label)
        scroll.setAccessibilityIdentifier(id)
        let document = NSView(frame: NSRect(x: 0, y: 0, width: 224, height: 900))
        for index in 0..<6 {
            let row = NSTextField(labelWithString: "\(label) \(index + 1)")
            row.frame = NSRect(x: 12, y: 866 - 160 * index, width: 200, height: 20)
            document.addSubview(row)
        }
        scroll.documentView = document
        scroll.contentView.scroll(to: NSPoint(x: 0, y: document.bounds.height - scroll.contentView.bounds.height))
        scroll.reflectScrolledClipView(scroll.contentView)
    }

    private func refreshStatus() {
        let main = viewportPosition(primary)
        let second = viewportPosition(secondary)
        let message: String
        if second > 0.03 {
            message = "Second pane moved"
        } else if main > 0.97 {
            message = "Main pane at bottom"
        } else if main < 0.03 {
            message = "Both panes at top"
        } else {
            message = "Main pane scrolled"
        }
        if status.stringValue != message {
            status.stringValue = message
            status.setAccessibilityLabel(message)
        }
    }

    private func viewportPosition(_ scroll: NSScrollView) -> Double {
        guard let document = scroll.documentView else { return 0 }
        let visible = scroll.documentVisibleRect
        let bounds = document.bounds
        let offset = document.isFlipped ? visible.minY - bounds.minY : bounds.maxY - visible.maxY
        return offset / max(1, bounds.height - visible.height)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
}

@main
struct ScrollFixture {
    @MainActor
    static func main() {
        let app = NSApplication.shared
        let fixture = ScrollObservationFixture()
        app.delegate = fixture
        app.setActivationPolicy(.regular)
        withExtendedLifetime(fixture) { app.run() }
    }
}
