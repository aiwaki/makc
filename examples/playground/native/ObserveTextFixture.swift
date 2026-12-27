import AppKit

@MainActor
final class TextObservationFixture: NSObject, NSApplicationDelegate, NSWindowDelegate {
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 400, height: 250),
                                  styleMask: [.titled, .closable], backing: .buffered, defer: false)
    private let plain = NSTextField(string: "Before")
    private let secure = NSSecureTextField(string: "Fixture placeholder")
    private let status = NSTextField(labelWithString: "")
    private lazy var confirmation = NSButton(title: "Confirm value", target: self, action: #selector(confirmValue))
    private lazy var sheetButton = NSButton(title: "Open fixture sheet", target: self, action: #selector(openSheet))
    private lazy var saveButton = NSButton(title: "Open Save dialog", target: self, action: #selector(openSaveDialog))
    private var alert: NSAlert?
    private var sheetResult: NSApplication.ModalResponse?
    private let saveDirectory = ProcessInfo.processInfo.environment["MAKC_TEST_SAVE_DIR"]
    private var savePanel: NSSavePanel?
    private var saveResult: NSApplication.ModalResponse?
    private let probeSheetKeys = ProcessInfo.processInfo.environment["MAKC_TEST_SHEET_KEYS"] == "1"
    private var sheetKeysChecked = false
    private var confirmed: Bool?
    private var timer: Timer?

    func applicationDidFinishLaunching(_ notification: Notification) {
        window.title = "makc Text Fixture"
        window.delegate = self
        plain.setAccessibilityIdentifier("makc.text.plain")
        plain.setAccessibilityLabel("Plain text")
        secure.setAccessibilityIdentifier("makc.text.secure")
        secure.setAccessibilityLabel("Password")
        confirmation.setAccessibilityIdentifier("makc.text.confirm")
        sheetButton.setAccessibilityIdentifier("makc.text.open-sheet")
        var views: [NSView] = [
            NSTextField(labelWithString: "Plain text"), plain,
            NSTextField(labelWithString: "Password"), secure, confirmation, sheetButton, status,
        ]
        if saveDirectory != nil {
            saveButton.setAccessibilityIdentifier("makc.text.open-save")
            views.insert(saveButton, at: views.count - 1)
        }
        let stack = NSStackView(views: views)
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        guard let content = window.contentView else { return }
        content.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: content.topAnchor, constant: 16),
            stack.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 16),
            stack.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -16),
            plain.widthAnchor.constraint(equalTo: stack.widthAnchor),
            secure.widthAnchor.constraint(equalTo: stack.widthAnchor),
        ])
        refreshStatus()
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate()
        timer = Timer.scheduledTimer(withTimeInterval: 0.1, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.refreshStatus() }
        }
    }

    private var matchesFixtureText: Bool {
        plain.stringValue.utf8.elementsEqual("Cafe\u{301} \u{03BB} \u{1F680}".utf8)
    }

    @objc private func confirmValue() {
        confirmed = matchesFixtureText
        refreshStatus()
    }

    @objc private func openSaveDialog() {
        guard let saveDirectory, savePanel == nil, alert == nil else { return }
        guard matchesFixtureText else {
            confirmed = false
            refreshStatus()
            return
        }
        let panel = NSSavePanel()
        panel.directoryURL = URL(fileURLWithPath: saveDirectory, isDirectory: true)
        panel.nameFieldStringValue = "makc-should-not-save.txt"
        saveResult = nil
        savePanel = panel
        panel.beginSheetModal(for: window) { [weak self] response in
            self?.savePanel = nil
            self?.saveResult = response
            self?.refreshStatus()
        }
    }

    @objc private func openSheet() {
        guard alert == nil else { return }
        let alert = NSAlert()
        alert.messageText = "Fixture confirmation"
        alert.icon = NSImage(size: NSSize(width: 48, height: 48), flipped: false) { rect in
            NSColor(srgbRed: 0.96, green: 0.03, blue: 0.65, alpha: 1).setFill()
            NSBezierPath(rect: rect).fill()
            return true
        }
        alert.addButton(withTitle: "Accept fixture sheet").setAccessibilityIdentifier("makc.sheet.accept")
        alert.addButton(withTitle: "Cancel fixture sheet").setAccessibilityIdentifier("makc.sheet.cancel")
        sheetResult = nil
        sheetKeysChecked = false
        self.alert = alert
        refreshStatus()
        alert.beginSheetModal(for: window) { [weak self] response in
            self?.alert = nil
            self?.sheetResult = response
            self?.refreshStatus()
        }
        // Approval in another app can leave Return or Escape arriving at this fixture.
        for button in alert.buttons { button.keyEquivalent = "" }
        alert.window.defaultButtonCell = nil
    }

    private func checkSheetKeysIfRequested() {
        guard probeSheetKeys, !sheetKeysChecked, let alert, alert.window.isKeyWindow else { return }
        sheetKeysChecked = true
        // Deliver events directly to the fixture window, never to the system queue.
        for (keyCode, characters) in [(UInt16(36), "\r"), (UInt16(53), "\u{1b}")] {
            guard let event = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [],
                                               timestamp: ProcessInfo.processInfo.systemUptime,
                                               windowNumber: alert.window.windowNumber, context: nil,
                                               characters: characters, charactersIgnoringModifiers: characters,
                                               isARepeat: false, keyCode: keyCode) else {
                preconditionFailure("Could not construct the fixture key event")
            }
            alert.window.sendEvent(event)
            if self.alert == nil { return }
        }
    }

    private func refreshStatus() {
        checkSheetKeysIfRequested()
        let message: String
        if secure.stringValue != "Fixture placeholder" {
            message = "Password was modified"
        } else if alert != nil {
            message = sheetKeysChecked ? "Fixture sheet open after Return and Escape" : "Fixture sheet open"
        } else if savePanel != nil {
            message = "Save dialog open"
        } else if let saveResult {
            message = saveResult == .cancel && matchesFixtureText ? "Save canceled" : "Unexpected save result"
        } else if let sheetResult {
            switch sheetResult {
            case .alertFirstButtonReturn: message = "Fixture sheet accepted"
            case .alertSecondButtonReturn: message = "Fixture sheet canceled"
            default: message = "Fixture sheet dismissed without a button"
            }
        } else if let confirmed {
            message = confirmed ? "Confirmed exact value" : "Confirmed wrong value"
        } else if matchesFixtureText {
            message = "Exact replacement verified"
        } else if plain.stringValue.isEmpty {
            message = "Plain field cleared"
        } else {
            message = "Ready"
        }
        if status.stringValue != message {
            status.stringValue = message
            status.setAccessibilityLabel(message)
        }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
}

@main
struct TextFixture {
    @MainActor
    static func main() {
        let app = NSApplication.shared
        let fixture = TextObservationFixture()
        app.delegate = fixture
        app.setActivationPolicy(.regular)
        withExtendedLifetime(fixture) { app.run() }
    }
}
