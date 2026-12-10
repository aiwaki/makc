import AppKit

@MainActor
final class LargeObservationFixture: NSObject, NSApplicationDelegate {
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 660, height: 408),
                                  styleMask: [.titled, .closable], backing: .buffered, defer: false)
    private let status = NSTextField(labelWithString: "Ready")
    private lazy var button = NSButton(title: "Confirm page two", target: self, action: #selector(confirm))

    func applicationDidFinishLaunching(_ notification: Notification) {
        window.title = "makc Large Tree Fixture"
        guard let content = window.contentView else { return }
        for i in 0..<160 {
            let label = NSTextField(labelWithString: "Cell \(i + 1)")
            label.font = .systemFont(ofSize: 11)
            label.frame = NSRect(x: 16 + (i % 10) * 64, y: 377 - (i / 10) * 21, width: 61, height: 17)
            content.addSubview(label)
        }
        button.setAccessibilityIdentifier("makc.large.confirm")
        button.frame = NSRect(x: 14, y: 15, width: 144, height: 25)
        content.addSubview(button)
        status.frame = NSRect(x: 172, y: 18, width: 300, height: 19)
        status.setAccessibilityLabel(status.stringValue)
        content.addSubview(status)
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate()
    }

    @objc private func confirm() {
        status.stringValue = "Page two button confirmed"
        status.setAccessibilityLabel(status.stringValue)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
}

@main
struct LargeFixture {
    @MainActor
    static func main() {
        let app = NSApplication.shared
        let fixture = LargeObservationFixture()
        app.delegate = fixture
        app.setActivationPolicy(.regular)
        withExtendedLifetime(fixture) { app.run() }
    }
}
