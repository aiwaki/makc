import AppKit

@main
struct ObserveTest {
    static func testScrollDispatch() throws {
        var focused = true
        var current = true
        var writes = 0
        func scroll(_ check: (Int) -> Bool) throws {
            try validateActionDispatch(scrollbar: 42, contains: check,
                                       focused: { focused }, current: { current })
            writes += 1
        }
        do {
            try scroll { _ in focused = false; return true }
            preconditionFailure("Focus was lost during the AX walk")
        } catch is ObservationError {}
        focused = true
        do {
            try scroll { _ in current = false; return true }
            preconditionFailure("The binding expired during the AX walk")
        } catch is ObservationError {}
        current = true
        do {
            try scroll { _ in false }
            preconditionFailure("An out-of-scope scrollbar was accepted")
        } catch is ObservationError {}
        try scroll { $0 == 42 }
        precondition(writes == 1)
    }

    @MainActor
    static func main() throws {
        let changes = SessionChanges()
        precondition(!changes.takeChange())
        // Local to this test process; do not lock the real desktop.
        NSWorkspace.shared.notificationCenter.post(name: NSWorkspace.sessionDidResignActiveNotification, object: nil)
        NSWorkspace.shared.notificationCenter.post(name: NSWorkspace.sessionDidBecomeActiveNotification, object: nil)
        precondition(changes.takeChange())
        precondition(!changes.takeChange())
        try testScrollDispatch()
        precondition(validActionText(""))
        precondition(validActionText(String(repeating: "\u{03BB}", count: 512)))
        precondition(!validActionText(String(repeating: "\u{03BB}", count: 513)))
        precondition(!validActionText("bad\u{0}value"))
        precondition(isPlainTextSubrole(""))
        precondition(isPlainTextSubrole("AXUnknown"))
        precondition(!isPlainTextSubrole("AXSecureTextField"))
        precondition(!isPlainTextSubrole("AXSearchField"))
        precondition(exactActionText("e\u{301}", "e\u{301}"))
        precondition(!exactActionText("\u{e9}", "e\u{301}"))
        precondition(ScrollRange(1, 1) == nil)
        precondition(ScrollRange(-Double.greatestFiniteMagnitude, Double.greatestFiniteMagnitude) == nil)
        let range = ScrollRange(-5, 15)!
        precondition(range.position(of: 5) == 0.5)
        precondition(range.position(of: 16) == nil)
        precondition(range.value(at: 0.75) == 10)
        precondition(AXEnabledState.unreported.permitsAction(for: "AXTextArea"))
        precondition(AXEnabledState.unreported.permitsAction(for: "AXScrollArea"))
        precondition(!AXEnabledState.unreported.permitsAction(for: "AXButton"))
        precondition(!AXEnabledState.unreported.permitsAction(for: "AXTextField"))
        precondition(!AXEnabledState.unreadable.permitsAction(for: "AXTextArea"))
        precondition(!AXEnabledState.known(false).permitsAction(for: "AXScrollArea"))
        let anonymousText = ObservationNode(role: "AXTextArea", label: nil, depth: 2, enabled: true,
                                            elementID: "document", action: .setText)
        let anonymousScroll = ObservationNode(role: "AXScrollArea", label: nil, depth: 1, enabled: true,
                                              elementID: "pane", action: .scroll)
        let unlabeledButton = ObservationNode(role: "AXButton", label: nil, depth: 2, enabled: true,
                                               elementID: "button", action: .press)
        let raw = ObservationTree(nodes: [anonymousText, anonymousScroll, unlabeledButton], truncated: false)
        let counts = ["document": 1, "pane": 1, "button": 1]
        let inferred = finalizeActionTree(raw, identifierCounts: counts)
        precondition(inferred.nodes[0].label == "Document text" && inferred.nodes[0].inferredLabel == true)
        precondition(inferred.nodes[1].label == "Scrollable area" && inferred.nodes[1].inferredLabel == true)
        precondition(inferred.nodes[2].action == nil)
        let multiple = finalizeActionTree(ObservationTree(nodes: [anonymousText,
            ObservationNode(role: "AXTextArea", label: "Other", depth: 2, enabled: false)], truncated: false),
            identifierCounts: counts)
        precondition(multiple.nodes[0].action == nil && multiple.nodes[0].inferredLabel == nil)
        let duplicate = finalizeActionTree(raw, identifierCounts: ["document": 2, "pane": 1, "button": 1])
        precondition(duplicate.nodes[0].action == nil)
        let incomplete = finalizeActionTree(ObservationTree(nodes: raw.nodes, truncated: true), identifierCounts: counts)
        precondition(incomplete.nodes.allSatisfy { $0.action == nil })
        let target = try ObservationTarget(["--pid", "123", "--title", "Test window"])
        precondition(target.matches(pid: 123, title: "Test window"))
        precondition(!target.matches(pid: 124, title: "Test window"))
        precondition(!target.matches(pid: 123, title: "Test window copy"))
        for invalid in [[], ["--pid", "0", "--title", "Title"], ["--pid", "123", "--title", ""]] {
            precondition((try? ObservationTarget(invalid)) == nil)
        }
        let sole = try uniqueWindow([42], layer: "test")
        precondition(sole == 42)
        precondition((try? uniqueWindow([] as [Int], layer: "test")) == nil)
        precondition((try? uniqueWindow([42, 43], layer: "test")) == nil)

        let owner = 42
        let sheet = 43
        let unrelated = 44
        precondition(selectActionFocus(owner: owner, directSheets: [], childrenComplete: true) { _ in
            preconditionFailure("An ordinary window should not query a sheet owner")
        } == owner)
        precondition(selectActionFocus(owner: owner, directSheets: [sheet], childrenComplete: true) { _ in owner } == sheet)
        precondition(selectActionFocus(owner: owner, directSheets: [sheet], childrenComplete: false) { _ in owner } == nil)
        precondition(selectActionFocus(owner: owner, directSheets: [sheet], childrenComplete: true) { _ in unrelated } == nil)
        precondition(selectActionFocus(owner: owner, directSheets: [sheet], childrenComplete: true) { _ in nil } == nil)
        precondition(selectActionFocus(owner: owner, directSheets: [sheet, unrelated], childrenComplete: true) { _ in owner } == nil)
        precondition(selectActionFocus(owner: owner, directSheets: [owner], childrenComplete: true) { _ in owner } == nil)
        let button = 1
        let group = 2
        let ownerButton = 3
        let unrelatedButton = 4
        let orphan = 5
        let parents = [button: group, group: sheet, sheet: owner, ownerButton: owner, unrelatedButton: unrelated]
        precondition(actionScopeContains(ownerButton, owner: owner, focusTarget: owner, windowOf: { _ in owner }) { _ in
            preconditionFailure("An ordinary window should not traverse parents")
        })
        precondition(!actionScopeContains(unrelatedButton, owner: owner, focusTarget: owner,
                                          windowOf: { _ in unrelated }, parentOf: { parents[$0] }))
        for (candidate, expected) in [(button, true), (ownerButton, false), (unrelatedButton, false), (orphan, false)] {
            precondition(actionScopeContains(candidate, owner: owner, focusTarget: sheet, windowOf: { _ in
                preconditionFailure("Sheet controls do not have to report AXWindow")
            }, parentOf: { parents[$0] }) == expected)
        }
        precondition(!actionScopeContains(button, owner: owner, focusTarget: sheet, windowOf: { _ in nil }) {
            $0 == button ? group : button
        })
        precondition(!actionScopeContains(100, owner: owner, focusTarget: sheet, windowOf: { _ in nil }) {
            $0 == 100 + ObservationTree.maxDepth ? sheet : $0 + 1
        })
        precondition(!actionScopeContains(button, owner: owner, focusTarget: sheet, shouldContinue: { false },
                                          windowOf: { _ in nil }) { _ in
            preconditionFailure("Parent reads continued past the observation budget")
        })

        let nodes = { (value: Int, depth: Int) in
            ObservationNode(role: "AXButton", label: String(value), depth: depth, enabled: true)
        }
        let cycle = collectTree(from: 0) { node, _ in ([1 - node], false) } describe: {
            nodes($0, $1)
        }
        precondition(cycle.nodes.map(\.label) == ["0", "1"] && !cycle.truncated)

        let deep = collectTree(from: 0) { node, limit in
            limit == 0 ? ([], true) : ([node + 1], false)
        } describe: {
            nodes($0, $1)
        }
        precondition(deep.nodes.count == ObservationTree.maxDepth + 1 && deep.truncated)

        var nextID = 1
        let wide = collectTree(from: 0) { _, limit in
            if limit == 0 { return ([], true) }
            let start = nextID
            nextID += limit
            return (Array(start..<nextID), true)
        } describe: {
            nodes($0, $1)
        }
        precondition(wide.nodes.count == ObservationTree.maxNodes && wide.truncated)
        let last = try pageTree(wide, offset: 960)
        precondition(last.nodeCount == 1024 && last.tree.nodes.count == 64 && last.tree.truncated && last.nextOffset == nil)
        let first = try pageTree(wide, offset: 0)
        precondition(first.tree.nodes.count == 128 && first.nextOffset == 128)
        precondition((try? pageTree(wide, offset: 1024)) == nil)
        precondition((try? pageTree(wide, offset: -1)) == nil)

        let stopped = collectTree(from: 0, shouldContinue: { false }) { _, _ in
            preconditionFailure("accessibility reads continued past the observation budget")
        } describe: {
            nodes($0, $1)
        }
        precondition(stopped.nodes.isEmpty && stopped.truncated)
        print("PASS: exact window binding, modal action scope, and bounded accessibility traversal.")
    }
}
