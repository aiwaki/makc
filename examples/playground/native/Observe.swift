import AppKit
import ApplicationServices
import CryptoKit
import Darwin
import ScreenCaptureKit

struct ObservationError: LocalizedError {
    let message: String
    var errorDescription: String? { message }

    init(_ message: String) { self.message = message }
}

struct ObservationTarget {
    let pid: pid_t
    let title: String
    let windowID: CGWindowID?
    let processStartUS: UInt64?

    init(_ arguments: [String]) throws {
        guard arguments.count == 4 || arguments.count == 6, arguments[0] == "--pid", arguments[2] == "--title",
              let pid = pid_t(arguments[1]), pid > 0, !arguments[3].isEmpty,
              arguments[3].utf8.count <= 512 else {
            throw ObservationError("Usage: makc-observe --pid <pid> --title <exact window title>")
        }
        self.pid = pid
        self.title = arguments[3]
        if arguments.count == 6 {
            let idPrefix = "--window-id="
            let startPrefix = "--process-start="
            guard arguments[4].hasPrefix(idPrefix), arguments[5].hasPrefix(startPrefix),
                  let id = CGWindowID(arguments[4].dropFirst(idPrefix.count)), id > 0,
                  let start = UInt64(arguments[5].dropFirst(startPrefix.count)), start > 0 else {
                throw ObservationError("Invalid selected window identity.")
            }
            self.windowID = id
            self.processStartUS = start
        } else {
            self.windowID = nil
            self.processStartUS = nil
        }
    }

    func matches(pid: pid_t, title: String?) -> Bool {
        self.pid == pid && self.title == title
    }
}

func uniqueWindow<T>(_ matches: [T], layer: String) throws -> T {
    switch matches.count {
    case 1: return matches[0]
    case 0: throw ObservationError("No matching \(layer) window. Check its PID, title, and visibility.")
    default: throw ObservationError("More than one \(layer) window matched. Give the target a unique title.")
    }
}

struct ObservationNode: Encodable {
    let role: String
    var label: String?
    let depth: Int
    var enabled: Bool?
    var elementID: String? = nil
    var action: ElementAction? = nil
    var scrollPosition: Double? = nil
    var inferredLabel: Bool? = nil

    enum CodingKeys: String, CodingKey {
        case role, label, depth, enabled, elementID, action
        case scrollPosition = "scroll_position"
        case inferredLabel = "inferred_label"
    }
}

struct ObservationTree: Encodable {
    static let pageSize = 128
    static let maxNodes = 1024
    static let maxDepth = 16
    static let maxChildren = 256

    let nodes: [ObservationNode]
    let truncated: Bool
}

struct ObservationPage {
    let tree: ObservationTree
    let nodeCount: Int
    let nodeOffset: Int
    let nextOffset: Int?
}

func pageTree(_ tree: ObservationTree, offset: Int) throws -> ObservationPage {
    guard offset >= 0, offset < tree.nodes.count else {
        throw ObservationError("The page offset is outside the observed tree.")
    }
    let end = min(offset + ObservationTree.pageSize, tree.nodes.count)
    return ObservationPage(tree: ObservationTree(nodes: Array(tree.nodes[offset..<end]), truncated: tree.truncated),
                           nodeCount: tree.nodes.count, nodeOffset: offset, nextOffset: end < tree.nodes.count ? end : nil)
}

struct ObservationImage: Encodable {
    let width: Int
    let height: Int
    let mimeType = "image/jpeg"
    let data: Data
}

struct WindowObservation: Encodable {
    let pid: pid_t
    let windowID: CGWindowID
    let title: String
    let processStartUS: UInt64
    let observedAt: Date
    let focused: Bool
    let tree: ObservationTree
    let image: ObservationImage
    let treeFingerprint: String
    let actionFingerprint: String?
    let nodeCount: Int
    let nodeOffset: Int
    let nextOffset: Int?

    enum CodingKeys: String, CodingKey {
        case pid, windowID, title, processStartUS, observedAt, focused, tree, image, treeFingerprint, actionFingerprint
        case nodeCount = "node_count"
        case nodeOffset = "node_offset"
        case nextOffset = "next_offset"
    }
}

enum ElementAction: String, Encodable {
    case press
    case setText = "set_text"
    case scroll
}

struct ActionRequest: Decodable {
    let windowID: CGWindowID
    let processStartUS: UInt64
    let fingerprint: String
    let elementID: String
    let expiresAtMS: Int64
    let text: String?
    let position: Double?

    var isFresh: Bool { Double(expiresAtMS) > Date().timeIntervalSince1970 * 1000 }
}

struct ActionReceipt: Encodable {
    let outcome: String
    var position: Double? = nil
}

private struct AXSnapshot {
    let window: AXUIElement
    let focusTarget: AXUIElement?
    let tree: ObservationTree
    let elements: [String: [AXUIElement]]

    func containsActionTarget(_ element: AXUIElement) -> Bool {
        guard let focusTarget else { return false }
        return isInActionScope(element, focusTarget: focusTarget, window: window)
    }

    func fingerprint(in frame: CGRect) throws -> String {
        struct Fingerprint: Encodable {
            let frame: CGRect
            let tree: ObservationTree
        }
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        return SHA256.hash(data: try encoder.encode(Fingerprint(frame: frame, tree: tree)))
            .map { String(format: "%02x", $0) }.joined()
    }
}

@available(macOS 14.0, *)
@MainActor
func observe(_ target: ObservationTarget, offerActions: Bool = false, nodeOffset: Int = 0) async throws -> WindowObservation {
    let startedAt = try prepare(target)
    let window = try await captureWindow(target)
    guard processStart(target.pid) == startedAt else { throw ObservationError("The selected process changed.") }
    let snapshot = try readTree(target, frame: window.frame, offerActions: offerActions)
    let image = try await capture(window)
    let fresh = try await captureWindow(target)
    guard processStart(target.pid) == startedAt, fresh.windowID == window.windowID, fresh.frame == window.frame else {
        throw ObservationError("The window changed during observation. Try again.")
    }
    var current = snapshot
    var focused = isFocused(target, snapshot.focusTarget)
    var treeFingerprint = try snapshot.fingerprint(in: window.frame)
    var fingerprint: String?
    if offerActions, focused, !snapshot.tree.truncated {
        current = try readTree(target, frame: fresh.frame, offerActions: true)
        focused = isFocused(target, current.focusTarget)
        // Apps can populate additional accessibility nodes during capture.
        // Keep the observation, but don't arm actions against that transition.
        let currentFingerprint = try current.fingerprint(in: fresh.frame)
        if focused, !current.tree.truncated, currentFingerprint == treeFingerprint {
            fingerprint = currentFingerprint
        }
        treeFingerprint = currentFingerprint
    }
    let page = try pageTree(current.tree, offset: nodeOffset)
    return WindowObservation(pid: target.pid, windowID: window.windowID, title: target.title, processStartUS: startedAt,
                             observedAt: Date(), focused: focused, tree: page.tree, image: image,
                             treeFingerprint: treeFingerprint, actionFingerprint: fingerprint,
                             nodeCount: page.nodeCount, nodeOffset: page.nodeOffset, nextOffset: page.nextOffset)
}

@MainActor
private func prepare(_ target: ObservationTarget) throws -> UInt64 {
    let startedAt = processStart(target.pid)
    if let expected = target.processStartUS, startedAt != expected {
        throw ObservationError("The selected process changed or is no longer running.")
    }
    guard let startedAt else {
        throw ObservationError("The specified process is not running.")
    }
    guard AXIsProcessTrusted() else {
        throw ObservationError("Accessibility permission is not granted to the launching app. No permission was requested.")
    }
    try prepareScreenAccess()
    return startedAt
}

private func processStart(_ pid: pid_t) -> UInt64? {
    var info = proc_bsdinfo()
    let size = Int32(MemoryLayout<proc_bsdinfo>.size)
    guard proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, size) == size, info.pbi_start_tvsec > 0 else { return nil }
    return info.pbi_start_tvsec * 1_000_000 + info.pbi_start_tvusec
}

@available(macOS 14.0, *)
private func captureWindow(_ target: ObservationTarget) async throws -> SCWindow {
    let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
    let matching = content.windows.filter {
        guard let pid = $0.owningApplication?.processID else { return false }
        return $0.windowLayer == 0 && target.matches(pid: pid, title: $0.title)
    }
    if let expected = target.windowID {
        guard let window = matching.first(where: { $0.windowID == expected }) else {
            throw ObservationError("The selected window changed or is no longer visible.")
        }
        return window
    }
    return try uniqueWindow(matching, layer: "visible")
}

@MainActor
private func prepareScreenAccess() throws {
    guard CGPreflightScreenCaptureAccess() else {
        throw ObservationError("Screen Recording permission is not granted to the launching app. No permission was requested.")
    }
    // Initialize the window server connection before creating a capture filter.
    _ = NSApplication.shared
    if NSWorkspace.shared.frontmostApplication?.bundleIdentifier == "com.apple.loginwindow" {
        throw ObservationError("The desktop is locked. Unlock it and try again.")
    }
}

private struct ListedWindow: Encodable {
    let pid: pid_t
    let title: String
    let windowID: CGWindowID
    let processStartUS: UInt64
    let app: String
}

@MainActor
private func listWindows(appFilter: String?) async throws -> [ListedWindow] {
    try prepareScreenAccess()
    let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
    var listed: [ListedWindow] = []
    for window in content.windows {
        guard window.windowLayer == 0, window.windowID > 0,
              let owner = window.owningApplication, owner.processID > 0 else { continue }
        if let filter = appFilter,
           owner.applicationName.caseInsensitiveCompare(filter) != .orderedSame,
           owner.bundleIdentifier.caseInsensitiveCompare(filter) != .orderedSame { continue }
        let app = owner.applicationName.isEmpty ? owner.bundleIdentifier : owner.applicationName
        guard !app.isEmpty, app.utf8.count <= 512, !app.utf8.contains(0),
              let title = window.title, !title.isEmpty, title.utf8.count <= 512, !title.utf8.contains(0),
              let startedAt = processStart(owner.processID) else { continue }
        listed.append(ListedWindow(pid: owner.processID, title: title, windowID: window.windowID,
                                   processStartUS: startedAt, app: app))
        if listed.count == 128 { break }
    }
    return listed
}

@available(macOS 14.0, *)
@MainActor
private func capture(_ window: SCWindow) async throws -> ObservationImage {
    let size = window.frame.size
    guard size.width > 0, size.height > 0, size.width.isFinite, size.height.isFinite else {
        throw ObservationError("Invalid window dimensions.")
    }
    let scale = min(1.0, 960 / max(size.width, size.height))
    let configuration = SCStreamConfiguration()
    configuration.width = max(1, Int((size.width * scale).rounded()))
    configuration.height = max(1, Int((size.height * scale).rounded()))
    configuration.showsCursor = false
    configuration.ignoreShadowsSingleWindow = true
    configuration.capturesAudio = false
    let filter = SCContentFilter(desktopIndependentWindow: window)
    let bitmap = try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: configuration)
    guard bitmap.width <= 960, bitmap.height <= 960,
          let jpeg = NSBitmapImageRep(cgImage: bitmap).representation(using: .jpeg, properties: [.compressionFactor: 0.72]),
          !jpeg.isEmpty, jpeg.count <= 512 * 1024 else {
        throw ObservationError("Could not encode the window image within the snapshot limits.")
    }
    return ObservationImage(width: bitmap.width, height: bitmap.height, data: jpeg)
}

private func axValue(_ element: AXUIElement, _ attribute: String) -> CFTypeRef? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(element, attribute as CFString, &value) == .success else { return nil }
    return value
}

enum AXEnabledState {
    case known(Bool), unreported, unreadable

    var value: Bool? {
        if case let .known(enabled) = self { return enabled }
        return nil
    }

    func permitsAction(for role: String) -> Bool {
        switch self {
        case let .known(enabled): return enabled
        case .unreported: return role == kAXTextAreaRole || role == kAXScrollAreaRole
        case .unreadable: return false
        }
    }
}

private func axEnabledState(_ element: AXUIElement) -> AXEnabledState {
    var raw: CFTypeRef?
    switch AXUIElementCopyAttributeValue(element, kAXEnabledAttribute as CFString, &raw) {
    case .noValue, .attributeUnsupported: return .unreported
    case .success:
        guard let value = raw as? Bool else { return .unreadable }
        return .known(value)
    default: return .unreadable
    }
}

@MainActor
private func isFocused(_ target: ObservationTarget, _ focusTarget: AXUIElement?) -> Bool {
    let app = AXUIElementCreateApplication(target.pid)
    guard let focusTarget, let focused = axValue(app, kAXFocusedWindowAttribute),
          CFEqual(focused, focusTarget) else { return false }
    return NSWorkspace.shared.frontmostApplication?.processIdentifier == target.pid
}

func selectActionFocus<Window: Equatable>(owner: Window, directSheets: [Window], childrenComplete: Bool,
                                          ownerOf: (Window) -> Window?) -> Window? {
    if directSheets.isEmpty { return owner }
    guard childrenComplete, directSheets.count == 1, let sheet = directSheets.first,
          sheet != owner, ownerOf(sheet) == owner else { return nil }
    return sheet
}

func actionScopeContains<Element: Hashable>(_ element: Element, owner: Element, focusTarget: Element,
                                           shouldContinue: () -> Bool = { true },
                                           windowOf: (Element) -> Element?, parentOf: (Element) -> Element?) -> Bool {
    if focusTarget == owner { return shouldContinue() && windowOf(element) == owner }
    // System Save sheet controls may not report the sheet as their top-level element.
    var current = element
    var seen: Set<Element> = [element]
    for _ in 0..<ObservationTree.maxDepth {
        guard current != owner, shouldContinue(), let parent = parentOf(current),
              parent != owner, seen.insert(parent).inserted else { return false }
        if parent == focusTarget { return true }
        current = parent
    }
    return false
}

private func axElementAttribute(_ element: AXUIElement, _ attribute: String) -> AXUIElement? {
    guard let value = axValue(element, attribute), CFGetTypeID(value) == AXUIElementGetTypeID() else {
        return nil
    }
    return (value as! AXUIElement)
}

private func isInActionScope(_ element: AXUIElement, focusTarget: AXUIElement, window: AXUIElement,
                             shouldContinue: () -> Bool = { true }) -> Bool {
    actionScopeContains(element, owner: window, focusTarget: focusTarget, shouldContinue: shouldContinue) {
        axElementAttribute($0, kAXWindowAttribute)
    } parentOf: {
        axElementAttribute($0, kAXParentAttribute)
    }
}

private func sameFrame(_ element: AXUIElement, _ frame: CGRect) -> Bool {
    guard let position = axValue(element, kAXPositionAttribute), CFGetTypeID(position) == AXValueGetTypeID(),
          let size = axValue(element, kAXSizeAttribute), CFGetTypeID(size) == AXValueGetTypeID() else { return false }
    var point = CGPoint.zero
    var dimensions = CGSize.zero
    guard AXValueGetValue(position as! AXValue, .cgPoint, &point),
          AXValueGetValue(size as! AXValue, .cgSize, &dimensions) else { return false }
    return abs(point.x - frame.minX) <= 2 && abs(point.y - frame.minY) <= 2
        && abs(dimensions.width - frame.width) <= 2 && abs(dimensions.height - frame.height) <= 2
}

private func axChildren(_ element: AXUIElement, limit: Int) -> (children: [AXUIElement], incomplete: Bool) {
    var count = 0
    let result = AXUIElementGetAttributeValueCount(element, kAXChildrenAttribute as CFString, &count)
    if result == .attributeUnsupported || result == .noValue { return ([], false) }
    guard result == .success else { return ([], true) }
    guard count > 0 else { return ([], false) }
    guard limit > 0 else { return ([], true) }
    var values: CFArray?
    guard AXUIElementCopyAttributeValues(element, kAXChildrenAttribute as CFString,
                                         0, min(limit, count), &values) == .success,
          let children = values as? [AXUIElement] else { return ([], true) }
    return (children, count > children.count)
}

private func readTree(_ target: ObservationTarget, frame: CGRect, offerActions: Bool) throws -> AXSnapshot {
    let app = AXUIElementCreateApplication(target.pid)
    guard AXUIElementSetMessagingTimeout(app, 0.25) == .success,
          let windows = axValue(app, kAXWindowsAttribute) as? [AXUIElement] else {
        throw ObservationError("Could not read the target application's accessibility windows.")
    }
    let window = try uniqueWindow(windows.filter {
        (axValue($0, kAXTitleAttribute) as? String) == target.title && sameFrame($0, frame)
    }, layer: "accessibility")
    let clock = ContinuousClock()
    let deadline = clock.now + .seconds(2)
    let withinBudget = { clock.now < deadline }
    let rootChildren = axChildren(window, limit: ObservationTree.maxChildren)
    let sheets = rootChildren.children.filter { (axValue($0, kAXRoleAttribute) as? String) == kAXSheetRole }
    // AppKit moves AXFocusedWindow to the attached sheet, which belongs to the selected window.
    let focusTarget = selectActionFocus(owner: window, directSheets: sheets, childrenComplete: !rootChildren.incomplete) {
        axElementAttribute($0, kAXWindowAttribute)
    }
    var elements: [String: [AXUIElement]] = [:]
    let raw = collectTree(from: window, shouldContinue: withinBudget) { element, limit in
        return CFEqual(element, window) ? rootChildren : axChildren(element, limit: limit)
    } describe: { element, depth in
        let role = axValue(element, kAXRoleAttribute) as? String ?? "AXUnknown"
        let title = axValue(element, kAXTitleAttribute) as? String
        let description = axValue(element, kAXDescriptionAttribute) as? String
        let enabled = axEnabledState(element)
        var node = ObservationNode(role: String(role.prefix(80)),
                                   label: (title?.isEmpty == false ? title : description).map { String($0.prefix(160)) },
                                   depth: depth,
                                   enabled: enabled.value)
        if offerActions, role == kAXButtonRole || role == kAXTextFieldRole || role == kAXTextAreaRole || role == kAXScrollAreaRole,
           let id = axValue(element, kAXIdentifierAttribute) as? String, !id.isEmpty, id.utf8.count <= 256 {
            elements[id, default: []].append(element)
            if let focusTarget, isInActionScope(element, focusTarget: focusTarget, window: window, shouldContinue: withinBudget),
               let candidate = actionCandidate(element, role: role, enabled: enabled, window: window) {
                node.enabled = true
                node.elementID = id
                node.action = candidate.action
                node.scrollPosition = candidate.scroller?.position
            }
        }
        return node
    }
    let tree = finalizeActionTree(raw, identifierCounts: elements.mapValues(\.count))
    return AXSnapshot(window: window, focusTarget: focusTarget, tree: tree, elements: elements)
}

func finalizeActionTree(_ raw: ObservationTree, identifierCounts: [String: Int]) -> ObservationTree {
    let roleCounts = raw.nodes.reduce(into: [String: Int]()) { $0[$1.role, default: 0] += 1 }
    return ObservationTree(nodes: raw.nodes.map { entry in
        var node = entry
        guard let id = node.elementID else { return node }
        if !raw.truncated, identifierCounts[id] == 1, node.label?.isEmpty != false, roleCounts[node.role] == 1 {
            if node.role == kAXTextAreaRole && node.action == .setText {
                node.label = "Document text"
                node.inferredLabel = true
            } else if node.role == kAXScrollAreaRole && node.action == .scroll {
                node.label = "Scrollable area"
                node.inferredLabel = true
            }
        }
        if raw.truncated || identifierCounts[id] != 1 || node.label?.isEmpty != false {
            node.elementID = nil
            node.action = nil
        }
        return node
    }, truncated: raw.truncated)
}

struct ScrollRange {
    let minimum: Double
    let maximum: Double

    init?(_ minimum: Double, _ maximum: Double) {
        guard minimum.isFinite, maximum.isFinite, maximum > minimum, (maximum - minimum).isFinite else { return nil }
        self.minimum = minimum
        self.maximum = maximum
    }

    func position(of value: Double) -> Double? {
        guard value >= minimum && value <= maximum else { return nil }
        return (value - minimum) / (maximum - minimum)
    }

    func value(at position: Double) -> Double {
        if position == 1 { return maximum }
        return minimum + position * (maximum - minimum)
    }
}

private struct VerticalScroller {
    let element: AXUIElement
    let range: ScrollRange
    let position: Double
}

private enum ScrollBound {
    case number(Double), missing, invalid
}

private func scrollBound(_ bar: AXUIElement, _ attribute: String) -> ScrollBound {
    var value: CFTypeRef?
    switch AXUIElementCopyAttributeValue(bar, attribute as CFString, &value) {
    case .noValue, .attributeUnsupported: return .missing
    case .success:
        guard let value, CFGetTypeID(value) == CFNumberGetTypeID(), let number = value as? NSNumber else { return .invalid }
        return .number(number.doubleValue)
    default: return .invalid
    }
}

private func verticalScroller(in area: AXUIElement, window: AXUIElement) -> VerticalScroller? {
    guard let raw = axValue(area, kAXVerticalScrollBarAttribute), CFGetTypeID(raw) == AXUIElementGetTypeID() else { return nil }
    let bar = raw as! AXUIElement
    guard (axValue(bar, kAXRoleAttribute) as? String) == kAXScrollBarRole,
          (axValue(bar, kAXEnabledAttribute) as? Bool) == true,
          let parentWindow = axValue(bar, kAXWindowAttribute), CFEqual(parentWindow, window),
          case let .number(value) = scrollBound(bar, kAXValueAttribute) else { return nil }
    var settable: DarwinBoolean = false
    guard AXUIElementIsAttributeSettable(bar, kAXValueAttribute as CFString, &settable) == .success,
          settable.boolValue else { return nil }
    let range: ScrollRange?
    switch (scrollBound(bar, kAXMinValueAttribute), scrollBound(bar, kAXMaxValueAttribute)) {
    case let (.number(minimum), .number(maximum)):
        range = ScrollRange(minimum, maximum)
    case (.missing, .missing):
        // AppKit scrollers have a unit range and can omit AXMinValue and AXMaxValue.
        range = ScrollRange(0, 1)
    default: return nil
    }
    guard let range, let position = range.position(of: value) else { return nil }
    return VerticalScroller(element: bar, range: range, position: position)
}

private func actionCandidate(_ element: AXUIElement, role: String, enabled: AXEnabledState, window: AXUIElement)
    -> (action: ElementAction, scroller: VerticalScroller?)? {
    guard enabled.permitsAction(for: role) else { return nil }
    if role == kAXScrollAreaRole {
        guard let bar = verticalScroller(in: element, window: window) else { return nil }
        return (.scroll, bar)
    }
    guard let action = availableAction(element, role: role) else { return nil }
    return (action, nil)
}

private func availableAction(_ element: AXUIElement, role: String) -> ElementAction? {
    if role == kAXButtonRole {
        var actions: CFArray?
        if AXUIElementCopyActionNames(element, &actions) == .success,
           (actions as? [String])?.contains(kAXPressAction as String) == true {
            return .press
        }
        return nil
    }
    guard role == kAXTextFieldRole || role == kAXTextAreaRole else { return nil }
    var subrole: CFTypeRef?
    let result = AXUIElementCopyAttributeValue(element, kAXSubroleAttribute as CFString, &subrole)
    switch result {
    case .noValue, .attributeUnsupported: break
    case .success:
        // A sensitive or specialized text control must not become a generic writer.
        guard let name = subrole as? String, isPlainTextSubrole(name) else { return nil }
    default: return nil
    }
    var settable: DarwinBoolean = false
    guard AXUIElementIsAttributeSettable(element, kAXValueAttribute as CFString, &settable) == .success,
          settable.boolValue else { return nil }
    return .setText
}

func isPlainTextSubrole(_ subrole: String) -> Bool {
    subrole.isEmpty || subrole == kAXUnknownSubrole
}

func validActionText(_ text: String) -> Bool {
    text.utf8.count <= 1024 && !text.utf8.contains(0)
}

func exactActionText(_ actual: String, _ expected: String) -> Bool {
    // Swift String equality would also accept canonically equivalent text.
    actual.utf8.elementsEqual(expected.utf8)
}

// Walking the scrollbar's AX parents can block. Finish that work before
// checking foreground ownership and expiry, not between the checks and write.
func validateActionDispatch<Bar>(scrollbar: Bar?, contains: (Bar) -> Bool,
                                 focused: () -> Bool, current: () -> Bool) throws {
    if let scrollbar, !contains(scrollbar) {
        throw ObservationError("The scrollbar is outside the selected window or sheet.")
    }
    guard focused() else {
        throw ObservationError("The selected window does not have foreground keyboard focus.")
    }
    guard current() else {
        throw ObservationError("The selected process changed or the snapshot expired.")
    }
}

@available(macOS 14.0, *)
@MainActor
func perform(_ target: ObservationTarget, request: ActionRequest, action: ElementAction) async throws -> ActionReceipt {
    if action == .setText, request.text.map(validActionText) != true {
        throw ObservationError("Text must contain at most 1024 UTF-8 bytes and no NUL.")
    }
    if action == .scroll, request.position.map({ $0.isFinite && $0 >= 0 && $0 <= 1 }) != true {
        throw ObservationError("Scroll position must be a number from 0 to 1.")
    }
    guard request.isFresh else { throw ObservationError("The snapshot expired. Observe the window again.") }
    let startedAt = try prepare(target)
    guard startedAt == request.processStartUS else { throw ObservationError("The selected process changed.") }
    guard NSWorkspace.shared.frontmostApplication?.processIdentifier == target.pid else {
        throw ObservationError("The selected window does not have foreground keyboard focus.")
    }
    let window = try await captureWindow(target)
    guard window.windowID == request.windowID else { throw ObservationError("The selected window changed.") }
    let snapshot = try readTree(target, frame: window.frame, offerActions: true)
    guard !snapshot.tree.truncated, try snapshot.fingerprint(in: window.frame) == request.fingerprint,
          snapshot.tree.nodes.contains(where: { $0.elementID == request.elementID && $0.action == action }),
          let element = snapshot.elements[request.elementID]?.first else {
        throw ObservationError("The window or target changed. Observe the window again.")
    }
    guard sameFrame(snapshot.window, window.frame), snapshot.containsActionTarget(element),
          let currentRole = axValue(element, kAXRoleAttribute) as? String,
          let candidate = actionCandidate(element, role: currentRole,
                                          enabled: axEnabledState(element), window: snapshot.window),
          candidate.action == action,
          (axValue(element, kAXIdentifierAttribute) as? String) == request.elementID else {
        throw ObservationError("The selected window or target moved or changed. Observe the window again.")
    }
    if currentRole == kAXTextFieldRole, let text = request.text,
       text.unicodeScalars.contains(where: CharacterSet.newlines.contains) {
        throw ObservationError("A single-line text field does not accept line breaks.")
    }
    try validateActionDispatch(scrollbar: candidate.scroller?.element, contains: snapshot.containsActionTarget,
                               focused: { isFocused(target, snapshot.focusTarget) },
                               current: { processStart(target.pid) == startedAt && request.isFresh })
    switch action {
    case .press:
        let result = AXUIElementPerformAction(element, kAXPressAction as CFString)
        return ActionReceipt(outcome: result == .success ? "accepted" : "unknown")
    case .setText:
        guard let text = request.text else { throw ObservationError("Missing replacement text.") }
        guard AXUIElementSetAttributeValue(element, kAXValueAttribute as CFString, text as CFString) == .success else {
            return ActionReceipt(outcome: "unknown")
        }
        guard snapshot.containsActionTarget(element),
              (axValue(element, kAXIdentifierAttribute) as? String) == request.elementID,
              let role = axValue(element, kAXRoleAttribute) as? String,
              availableAction(element, role: role) == .setText,
              let value = axValue(element, kAXValueAttribute) as? String,
              exactActionText(value, text) else {
            return ActionReceipt(outcome: "unverified")
        }
        return ActionReceipt(outcome: "verified")
    case .scroll:
        guard let position = request.position, let bar = candidate.scroller else {
            throw ObservationError("Missing position or scrollbar.")
        }
        let value = bar.range.value(at: position) as NSNumber
        guard AXUIElementSetAttributeValue(bar.element, kAXValueAttribute as CFString, value) == .success else {
            return ActionReceipt(outcome: "unknown")
        }
        guard let current = verticalScroller(in: element, window: snapshot.window), CFEqual(current.element, bar.element),
              snapshot.containsActionTarget(current.element) else {
            return ActionReceipt(outcome: "unverified")
        }
        let tolerance = 0.01 + Double.ulpOfOne
        return ActionReceipt(outcome: abs(current.position - position) <= tolerance ? "verified" : "unverified",
                             position: current.position)
    }
}

func collectTree<Node: Hashable>(
    from root: Node,
    shouldContinue: () -> Bool = { true },
    children: (Node, Int) -> ([Node], Bool),
    describe: (Node, Int) -> ObservationNode
) -> ObservationTree {
    var nodes: [ObservationNode] = []
    var seen = Set<Node>()
    var truncated = false
    func visit(_ node: Node, depth: Int) {
        guard seen.insert(node).inserted else { return }
        guard nodes.count < ObservationTree.maxNodes, shouldContinue() else {
            truncated = true
            return
        }
        nodes.append(describe(node, depth))
        let limit = depth >= ObservationTree.maxDepth ? 0 : ObservationTree.maxChildren
        let (descendants, incomplete) = children(node, limit)
        truncated = truncated || incomplete
        for child in descendants {
            visit(child, depth: depth + 1)
        }
    }
    visit(root, depth: 0)
    return ObservationTree(nodes: nodes, truncated: truncated)
}

// Keep the latch and pipe replies on the main run loop. A lock followed by
// an unlock between requests must not collapse into an unchanged "unlocked".
@MainActor
final class SessionChanges: NSObject {
    private var changed = false

    override init() {
        super.init()
        let distributed = DistributedNotificationCenter.default()
        for name in ["com.apple.screenIsLocked", "com.apple.screenIsUnlocked"] {
            distributed.addObserver(self, selector: #selector(invalidate(_:)), name: Notification.Name(name),
                                    object: nil, suspensionBehavior: .deliverImmediately)
        }
        let workspace = NSWorkspace.shared.notificationCenter
        for name in [NSWorkspace.sessionDidResignActiveNotification, NSWorkspace.sessionDidBecomeActiveNotification,
                     NSWorkspace.willSleepNotification, NSWorkspace.didWakeNotification] {
            workspace.addObserver(self, selector: #selector(invalidate(_:)), name: name, object: nil)
        }
    }

    @objc private func invalidate(_ notification: Notification) {
        changed = true
    }

    func takeChange() -> Bool {
        defer { changed = false }
        return changed
    }

    func run() {
        let input = DispatchSource.makeReadSource(fileDescriptor: STDIN_FILENO, queue: .main)
        input.setEventHandler { [self] in
            var request: UInt8 = 0
            guard Darwin.read(STDIN_FILENO, &request, 1) == 1, request == UInt8(ascii: "?") else { exit(0) }
            var response = takeChange() ? UInt8(ascii: "!") : UInt8(ascii: ".")
            guard Darwin.write(STDOUT_FILENO, &response, 1) == 1 else { exit(1) }
        }
        input.resume()
        withExtendedLifetime(input) { RunLoop.main.run() }
    }
}

#if !MAKC_OBSERVE_TEST
@main
struct Observe {
    @MainActor
    static func main() async {
        do {
            let args = Array(CommandLine.arguments.dropFirst())
            if args == ["--protocol-version"] {
                try FileHandle.standardOutput.write(contentsOf: Data("makc-observe-protocol 4\n".utf8))
                return
            }
            if args == ["--watch-session"] {
                SessionChanges().run()
                return
            }
            guard #available(macOS 14.0, *) else { throw ObservationError("makc-observe requires macOS 14 or later.") }
            let encoder = JSONEncoder()
            encoder.dateEncodingStrategy = .iso8601
            if args.first == "--list-windows" {
                guard args.count == 1 || (args.count == 3 && args[1] == "--app" && !args[2].isEmpty &&
                      args[2].utf8.count <= 512) else { throw ObservationError("Invalid window list options.") }
                let windows = try await listWindows(appFilter: args.count == 3 ? args[2] : nil)
                try FileHandle.standardOutput.write(contentsOf: encoder.encode(windows))
                return
            }
            let targetCount = args.dropFirst(4).first?.hasPrefix("--window-id=") == true ? 6 : 4
            let target = try ObservationTarget(Array(args.prefix(targetCount)))
            var options = Array(args.dropFirst(targetCount))
            let mode = options.first?.hasPrefix("--node-offset=") == false ? options.removeFirst() : ""
            let response: Data
            switch mode {
            case "--press", "--set-text", "--scroll":
                guard options.isEmpty else { throw ObservationError("Unexpected action options.") }
                var bytes = Data()
                let limit = 8192
                while bytes.count <= limit, let chunk = try FileHandle.standardInput.read(upToCount: limit + 1 - bytes.count),
                      !chunk.isEmpty {
                    bytes.append(chunk)
                }
                guard bytes.count <= limit else { throw ObservationError("The action request exceeds its size limit.") }
                let request = try JSONDecoder().decode(ActionRequest.self, from: bytes)
                let action: ElementAction = mode == "--press" ? .press : mode == "--set-text" ? .setText : .scroll
                response = try encoder.encode(await perform(target, request: request, action: action))
            case "", "--offer-actions":
                var offset = 0
                if !options.isEmpty {
                    let prefix = "--node-offset="
                    guard options.count == 1, options[0].hasPrefix(prefix),
                          let value = Int(options[0].dropFirst(prefix.count)), value >= 0, value < ObservationTree.maxNodes else {
                        throw ObservationError("Invalid observation page offset.")
                    }
                    offset = value
                }
                response = try encoder.encode(await observe(target, offerActions: mode == "--offer-actions", nodeOffset: offset))
            default:
                throw ObservationError("Unknown observation mode.")
            }
            try FileHandle.standardOutput.write(contentsOf: response)
            try FileHandle.standardOutput.write(contentsOf: Data([10]))
        } catch {
            FileHandle.standardError.write(Data("makc-observe: \(error.localizedDescription)\n".utf8))
            exit(EXIT_FAILURE)
        }
    }
}
#endif
