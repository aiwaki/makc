import AppKit

struct PreviewEvent: Decodable {
    let kind: String
    let step: Int
    let name: String?
    let state: String?
    let x: Int?
    let y: Int?
    let delayMs: Int?
    let delta: Int?

    var title: String { "Step \(step.formatted(.number.precision(.integerLength(2))))" }
}

@MainActor
final class TestSurface: NSView {
    var record: (String) -> Void = { _ in }
    private var cursor = CGPoint.zero
    private var pending: PreviewEvent?
    private var pressed: Set<String> = []

    override var isFlipped: Bool { true }
    override var acceptsFirstResponder: Bool { true }

    override func draw(_ dirtyRect: NSRect) {
        NSColor.controlBackgroundColor.setFill()
        bounds.fill()
        let grid = NSBezierPath()
        for x in stride(from: 0.5, to: bounds.width, by: 24) {
            grid.move(to: NSPoint(x: x, y: 0))
            grid.line(to: NSPoint(x: x, y: bounds.height))
        }
        for y in stride(from: 0.5, to: bounds.height, by: 24) {
            grid.move(to: NSPoint(x: 0, y: y))
            grid.line(to: NSPoint(x: bounds.width, y: y))
        }
        NSColor.separatorColor.setStroke()
        grid.stroke()
        let target = NSRect(x: 292, y: 122, width: 58, height: 52)
        NSColor.controlAccentColor.withAlphaComponent(0.13).setFill()
        NSBezierPath(roundedRect: target, xRadius: 6, yRadius: 6).fill()
        (pressed.isEmpty ? NSColor.controlAccentColor : NSColor.systemOrange).setFill()
        NSBezierPath(ovalIn: NSRect(x: cursor.x - 5, y: cursor.y - 5, width: 10, height: 10)).fill()
    }

    func reset() {
        cursor = .zero
        pressed.removeAll()
        needsDisplay = true
    }

    func release() {
        if !pressed.isEmpty {
            record("Cleared held controls in the test window")
            pressed.removeAll()
            needsDisplay = true
        }
    }

    func apply(_ action: PreviewEvent) {
        guard let window, window.isKeyWindow, NSApp.isActive else { return }
        let now = ProcessInfo.processInfo.systemUptime
        pending = action
        defer { pending = nil }
        let name = action.name ?? ""
        let down = action.state == "down"
        switch action.kind {
        case "move":
            cursor = NSPoint(x: max(0, min(CGFloat(action.x ?? 0), bounds.width - 1)),
                             y: max(0, min(CGFloat(action.y ?? 0), bounds.height - 1)))
            record("\(action.title)  Pointer to (\(Int(cursor.x)), \(Int(cursor.y)))")
            needsDisplay = true
        case "scroll":
            record("\(action.title)  \(name) scroll: \(action.delta ?? 0)")
        case "button":
            let type: NSEvent.EventType
            switch name {
            case "left": type = down ? .leftMouseDown : .leftMouseUp
            case "right": type = down ? .rightMouseDown : .rightMouseUp
            default: type = down ? .otherMouseDown : .otherMouseUp
            }
            if let event = NSEvent.mouseEvent(with: type, location: convert(cursor, to: nil), modifierFlags: [],
                                               timestamp: now, windowNumber: window.windowNumber,
                                               context: nil, eventNumber: action.step,
                                               clickCount: 1, pressure: down ? 1 : 0) {
                window.sendEvent(event)
            }
        case "key", "text":
            guard window.firstResponder === self else { return }
            if let event = NSEvent.keyEvent(with: action.kind == "text" || down ? .keyDown : .keyUp,
                                              location: .zero, modifierFlags: [], timestamp: now,
                                              windowNumber: window.windowNumber, context: nil,
                                              characters: name, charactersIgnoringModifiers: name,
                                              isARepeat: false, keyCode: 0) {
                window.sendEvent(event)
            }
        default:
            break
        }
    }

    private func receive(_ state: String) {
        guard let action = pending else { return }
        let name = action.name ?? ""
        let control = "\(action.kind) \(name)"
        if action.kind == "text" {
            record("\(action.title)  Text \(String(name.prefix(256)).debugDescription)")
        } else {
            if state == "down" { pressed.insert(control) } else { pressed.remove(control) }
            let onTarget = action.kind == "button" && state == "down"
                && NSRect(x: 292, y: 122, width: 58, height: 52).contains(cursor)
            record("\(action.title)  \(control) \(state)" + (onTarget ? " (target hit)" : ""))
        }
        needsDisplay = true
    }

    override func mouseDown(with event: NSEvent) { receive("down") }
    override func mouseUp(with event: NSEvent) { receive("up") }
    override func rightMouseDown(with event: NSEvent) { receive("down") }
    override func rightMouseUp(with event: NSEvent) { receive("up") }
    override func otherMouseDown(with event: NSEvent) { receive("down") }
    override func otherMouseUp(with event: NSEvent) { receive("up") }
    override func keyDown(with event: NSEvent) { receive("down") }
    override func keyUp(with event: NSEvent) { receive("up") }
}

@MainActor
final class Preview: NSObject, NSApplicationDelegate, NSWindowDelegate {
    private let events: [PreviewEvent]
    private let surface = TestSurface()
    private let status = NSTextField(labelWithString: "")
    private let trace = NSTextView()
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 660, height: 612),
                                  styleMask: [.titled, .closable, .miniaturizable], backing: .buffered, defer: false)
    private lazy var runButton = NSButton(title: "Run in test window", target: self, action: #selector(start))
    private lazy var stopButton = NSButton(title: "Stop", target: self, action: #selector(stop))
    private var run: Task<Void, Never>?

    init(events: [PreviewEvent]) { self.events = events }

    func applicationDidFinishLaunching(_ notification: Notification) {
        window.title = "makc Native Preview"
        window.delegate = self
        let heading = NSTextField(labelWithString: "Scenario replay")
        heading.font = .systemFont(ofSize: 24, weight: .semibold)
        setStatus("\(events.count) actions ready")
        status.textColor = .secondaryLabelColor
        runButton.setAccessibilityIdentifier("makc.preview.run")
        stopButton.setAccessibilityIdentifier("makc.preview.stop")
        stopButton.isEnabled = false
        stopButton.keyEquivalent = "\u{1B}"
        runButton.isEnabled = !events.isEmpty
        let tools = NSStackView(views: [runButton, stopButton, status])
        tools.spacing = 12

        surface.setAccessibilityElement(true)
        surface.setAccessibilityLabel("Local pointer and click target")
        trace.isEditable = false
        trace.font = .monospacedSystemFont(ofSize: 12, weight: .regular)
        trace.textContainerInset = NSSize(width: 8, height: 8)
        trace.setAccessibilityLabel("Event trace")
        let scroll = NSScrollView()
        scroll.borderType = .bezelBorder
        scroll.documentView = trace
        scroll.hasVerticalScroller = true
        trace.autoresizingMask = [.width]
        trace.isVerticallyResizable = true
        trace.textContainer?.widthTracksTextView = true
        surface.record = { [weak self] line in
            guard let self else { return }
            trace.textStorage?.append(NSAttributedString(string: line + "\n", attributes: [
                .font: NSFont.monospacedSystemFont(ofSize: 12, weight: .regular),
                .foregroundColor: NSColor.textColor
            ]))
            trace.scrollToEndOfDocument(nil)
        }

        let stack = NSStackView(views: [heading, tools, surface, scroll])
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 12
        stack.translatesAutoresizingMaskIntoConstraints = false
        guard let content = window.contentView else { return }
        content.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 18),
            stack.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -18),
            stack.topAnchor.constraint(equalTo: content.topAnchor, constant: 18),
            stack.bottomAnchor.constraint(equalTo: content.bottomAnchor, constant: -18),
            surface.widthAnchor.constraint(equalTo: stack.widthAnchor),
            surface.heightAnchor.constraint(equalToConstant: 320),
            scroll.widthAnchor.constraint(equalTo: stack.widthAnchor),
            scroll.heightAnchor.constraint(greaterThanOrEqualToConstant: 136)
        ])
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate()
    }

    @objc private func start() {
        guard run == nil, window.isKeyWindow, NSApp.isActive,
              window.makeFirstResponder(surface) else { return }
        trace.string = ""
        surface.reset()
        setStatus("Running")
        runButton.isEnabled = false
        stopButton.isEnabled = true
        run = Task { @MainActor in
            for event in events {
                guard !Task.isCancelled else { return }
                guard window.isKeyWindow, NSApp.isActive else {
                    finish("Stopped: window lost focus")
                    return
                }
                if event.kind == "pause" {
                    let delay = max(0, min(event.delayMs ?? 0, 5000))
                    surface.record("\(event.title)  Pause \(delay) ms")
                    do { try await Task.sleep(nanoseconds: UInt64(delay) * 1_000_000) } catch { return }
                } else {
                    surface.apply(event)
                    await Task.yield()
                }
            }
            if !Task.isCancelled { finish("Completed") }
        }
    }

    @objc private func stop() { finish("Stopped") }

    private func setStatus(_ message: String) {
        status.stringValue = message
        status.setAccessibilityLabel(message)
    }

    private func finish(_ message: String) {
        guard let run else { return }
        run.cancel()
        self.run = nil
        surface.release()
        setStatus(message)
        runButton.isEnabled = true
        stopButton.isEnabled = false
    }

    func windowDidResignKey(_ notification: Notification) { finish("Stopped: window lost focus") }
    func applicationDidResignActive(_ notification: Notification) { finish("Stopped: window lost focus") }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
}

#if !PLAYGROUND_TEST
@main
struct NativePreview {
    @MainActor
    static func main() {
        do {
            let data = try FileHandle.standardInput.readToEnd() ?? Data()
            let events = try JSONDecoder().decode([PreviewEvent].self, from: data)
            let app = NSApplication.shared
            let preview = Preview(events: events)
            app.delegate = preview
            app.setActivationPolicy(.regular)
            withExtendedLifetime(preview) { app.run() }
        } catch {
            FileHandle.standardError.write(Data("Native preview: \(error)\n".utf8))
            exit(EXIT_FAILURE)
        }
    }
}
#endif
