using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Web.Script.Serialization;
using System.Windows.Automation;

internal static class Observe
{
    private const int MaxTitleBytes = 512;
    private const int MaxWindows = 128;
    private const int MaxNodes = 128;
    private const int MaxDepth = 16;
    private const int MaxScanMilliseconds = 3000;
    private const int FocusGraceMilliseconds = 400;
    private const uint DesktopReadObjects = 1;
    private const uint GwOwner = 4;
    private const uint GaRoot = 2;
    private const int UserObjectName = 2;
    private const uint QueryLimitedInformation = 0x1000;
    private const int DwmwaCloaked = 14;
    private const int DwmwaExtendedFrameBounds = 9;
    private const long UnixEpochFileTime = 116444736000000000L;
    private const int MaxActionBytes = 8192;
    private const int MaxTextBytes = 1024;
    private static readonly char[] LineBreaks = { '\r', '\n', '\v', '\f', '\u0085', '\u2028', '\u2029' };

    private sealed class ObservationError : Exception
    {
        internal ObservationError(string message) : base(message) { }
    }

    private sealed class Target
    {
        internal Target Owner;
        public int pid { get; set; }
        public uint windowID { get; set; }
        public ulong processStartUS { get; set; }
        public string title { get; set; }
    }

    private sealed class Node
    {
        public string role { get; set; }
        public string label { get; set; }
        public bool enabled { get; set; }
        public int depth { get; set; }
        public string action { get; set; }
        public string elementID { get; set; }
        public double? scroll_position { get; set; }
        public bool inferred_label { get; set; }
    }

    private sealed class Candidate
    {
        internal AutomationElement Element;
        internal string Kind;
        internal string ID;
        internal string Label;
        internal System.Windows.Rect Bounds;
        internal double? Position;
        internal object Pattern;
        internal bool KeyboardFocused;
        internal bool RequireKeyboardFocus;

        internal bool Matches(Candidate fresh)
        {
            return SameControl(fresh) && Label == fresh.Label && Position == fresh.Position &&
                (!RequireKeyboardFocus || fresh.KeyboardFocused);
        }

        internal bool SameControl(Candidate fresh)
        {
            return fresh != null && Kind == fresh.Kind && ID == fresh.ID && Bounds == fresh.Bounds;
        }
    }

    private sealed class ActionRequest
    {
        public uint windowID { get; set; }
        public ulong processStartUS { get; set; }
        public string modalTitle { get; set; }
        public string fingerprint { get; set; }
        public string elementID { get; set; }
        public long expiresAtMS { get; set; }
        public double? position { get; set; }
        public string text { get; set; }
    }

    private sealed class Scan
    {
        internal readonly List<Node> Nodes = new List<Node>();
        internal readonly Dictionary<string, Candidate> Candidates = new Dictionary<string, Candidate>(StringComparer.Ordinal);
        internal readonly CacheRequest Properties;
        private readonly Rect bounds;
        private readonly bool offerActions;
        private readonly bool offerEdit;
        private readonly Stopwatch clock = Stopwatch.StartNew();
        private int visits;
        internal bool Truncated;

        internal Scan(Rect bounds, bool offerActions, bool offerEdit)
        {
            this.bounds = bounds;
            this.offerActions = offerActions;
            this.offerEdit = offerEdit;
            // Batch bounded per-node metadata, leaving names and values out of the cache.
            Properties = new CacheRequest { TreeScope = TreeScope.Element };
            Properties.Add(AutomationElement.ProcessIdProperty);
            Properties.Add(AutomationElement.IsOffscreenProperty);
            Properties.Add(AutomationElement.IsPasswordProperty);
            Properties.Add(AutomationElement.ControlTypeProperty);
            Properties.Add(AutomationElement.IsEnabledProperty);
            if (offerActions)
                Properties.Add(AutomationElement.IsScrollPatternAvailableProperty);
        }

        internal void IdentifyUnlabeledEdit()
        {
            Node[] unnamed = Nodes.Where(node => node.action == "set_text" && node.label.Length == 0).ToArray();
            if (unnamed.Length == 1)
            {
                unnamed[0].label = "Text field";
                unnamed[0].inferred_label = true;
                return;
            }
            Node[] focused = unnamed.Where(node => Candidates[node.elementID].KeyboardFocused).ToArray();
            Node selected = focused.Length == 1 ? focused[0] : null;
            foreach (Node node in unnamed)
            {
                if (node == selected)
                {
                    node.label = "Focused text field";
                    node.inferred_label = true;
                    Candidates[node.elementID].RequireKeyboardFocus = true;
                    continue;
                }
                Candidates.Remove(node.elementID);
                node.elementID = null;
                node.action = null;
            }
        }

        internal string Fingerprint()
        {
            // Hash the ordered tree and the bounds of all actionable elements.
            // A runtime ID alone can be reused by an accessibility provider.
            var data = new {
                window = new[] { bounds.Left, bounds.Top, bounds.Right, bounds.Bottom },
                nodes = Nodes,
                candidates = Candidates.OrderBy(entry => entry.Key, StringComparer.Ordinal).Select(entry => new {
                    id = entry.Key,
                    bounds = new[] { entry.Value.Bounds.X, entry.Value.Bounds.Y, entry.Value.Bounds.Width, entry.Value.Bounds.Height }
                }).ToArray()
            };
            byte[] raw = Encoding.UTF8.GetBytes(new JavaScriptSerializer().Serialize(data));
            using (var hash = SHA256.Create())
                return BitConverter.ToString(hash.ComputeHash(raw)).Replace("-", "").ToLowerInvariant();
        }

        private bool Exhausted
        {
            get { return visits >= MaxNodes || clock.ElapsedMilliseconds >= MaxScanMilliseconds; }
        }

        internal void Visit(AutomationElement element, int pid, int depth)
        {
            if (Exhausted)
            {
                Truncated = true;
                return;
            }
            visits++;
            var cached = element.Cached;
            if (cached.ProcessId != pid || cached.IsPassword || cached.IsOffscreen)
                return;

            ControlType type = cached.ControlType;
            // Some providers use the editable value as Name. Read neither for
            // edit and document controls, and do not walk their text descendants.
            bool editable = type == ControlType.Edit || type == ControlType.Document;
            string label = editable ? "" : element.Current.Name;
            if (!ValidTitle(label))
                label = "";
            var node = new Node {
                role = type.ProgrammaticName, label = label, enabled = cached.IsEnabled, depth = depth
            };
            Nodes.Add(node);
            if (offerActions && depth > 0 && node.enabled && MayHaveAction(element, type))
            {
                Candidate candidate = DescribeAction(element, pid, bounds, offerEdit);
                if (candidate != null)
                {
                    if (Candidates.ContainsKey(candidate.ID))
                        Truncated = true;
                    else
                        Candidates.Add(candidate.ID, candidate);
                    node.action = candidate.Kind;
                    node.elementID = candidate.ID;
                    node.scroll_position = candidate.Position;
                    if (candidate.Kind == "set_text")
                        node.label = candidate.Label;
                }
            }
            if (editable)
                return;

            if (depth == MaxDepth || Exhausted)
            {
                Truncated = true;
                return;
            }
            TreeWalker walker = TreeWalker.ControlViewWalker;
            AutomationElement child = walker.GetFirstChild(element, Properties);
            while (child != null)
            {
                Visit(child, pid, depth + 1);
                if (Exhausted)
                {
                    Truncated = true;
                    return;
                }
                child = walker.GetNextSibling(child, Properties);
            }
        }

        private bool MayHaveAction(AutomationElement element, ControlType type)
        {
            if (type == ControlType.Document)
                return false;
            if (type == ControlType.Edit)
                return offerEdit;
            return type == ControlType.Button ||
                Object.Equals(element.GetCachedPropertyValue(AutomationElement.IsScrollPatternAvailableProperty, true), true);
        }
    }

    // This control is never shown. Process both session notifications and
    // probe replies on its message loop, including while the MCP client is idle.
    private sealed class SessionWatch : System.Windows.Forms.Control
    {
        private const int WmWtsSessionChange = 0x02B1;
        private const uint NotifyForThisSession = 0;
        private bool changed;

        [DllImport("wtsapi32.dll")]
        private static extern bool WTSRegisterSessionNotification(IntPtr window, uint flags);
        [DllImport("wtsapi32.dll")]
        private static extern bool WTSUnRegisterSessionNotification(IntPtr window);

        protected override void WndProc(ref System.Windows.Forms.Message message)
        {
            if (message.Msg == WmWtsSessionChange)
                changed = true;
            base.WndProc(ref message);
        }

        private void Serve()
        {
            try
            {
                Stream input = Console.OpenStandardInput();
                Stream output = Console.OpenStandardOutput();
                while (input.ReadByte() == '?')
                {
                    bool invalidate = (bool)Invoke(new Func<bool>(delegate {
                        bool result = changed;
                        changed = false;
                        return result;
                    }));
                    output.WriteByte(invalidate ? (byte)'!' : (byte)'.');
                    output.Flush();
                }
            }
            catch (IOException) { /* The parent closed the pipe. */ }
            finally
            {
                BeginInvoke(new Action(System.Windows.Forms.Application.ExitThread));
            }
        }

        internal void Run()
        {
            Visible = false;
            IntPtr window = Handle;
            if (!WTSRegisterSessionNotification(window, NotifyForThisSession))
                throw new ObservationError("Cannot monitor the current Windows session.");
            try
            {
                var reader = new System.Threading.Thread(Serve) { IsBackground = true };
                reader.Start();
                System.Windows.Forms.Application.Run();
            }
            finally
            {
                WTSUnRegisterSessionNotification(window);
            }
        }
    }

    [MTAThread]
    private static int Main(string[] args)
    {
        try
        {
            Console.OutputEncoding = new UTF8Encoding(false);
            if (args.Length == 1 && args[0] == "--protocol-version")
            {
                Console.WriteLine("makc-observe-windows-protocol 9");
                return 0;
            }
            if (args.Length == 1 && args[0] == "--watch-session")
            {
                using (var watch = new SessionWatch())
                    watch.Run();
                return 0;
            }
            if (args.Length == 3 && args[0] == "--list-windows" && args[1] == "--pid")
            {
                Write(ListWindows(ParsePID(args[2])));
                return 0;
            }
            if (args.Length < 9 ||
                args[1] != "--pid" || args[3] != "--window-id" || args[5] != "--process-start" || args[7] != "--title")
                throw new ObservationError(
                    "Specify --observe, --press, --scroll or --set-text with --pid PID --window-id ID --process-start US --title TITLE.");
            uint id;
            ulong startedAt;
            if (!UInt32.TryParse(args[4], NumberStyles.None, CultureInfo.InvariantCulture, out id) || id == 0 ||
                !UInt64.TryParse(args[6], NumberStyles.None, CultureInfo.InvariantCulture, out startedAt) || startedAt == 0 ||
                !ValidTitle(args[8]))
                throw new ObservationError("The selected window identity is invalid.");
            var target = new Target {
                pid = ParsePID(args[2]), title = args[8], windowID = id, processStartUS = startedAt
            };
            bool observing = args[0] == "--observe";
            bool acting = args[0] == "--press" || args[0] == "--scroll" || args[0] == "--set-text";
            if (!observing && !acting)
                throw new ObservationError("Invalid Windows observation or action command.");
            bool includeImage = false, offerActions = false, offerEdit = false, followOwnedModal = false;
            foreach (string option in args.Skip(9))
            {
                if (option == "--image" && observing && !includeImage)
                    includeImage = true;
                else if (option == "--offer-actions" && observing && !offerActions)
                    offerActions = true;
                else if (option == "--offer-edit" && !offerEdit)
                    offerEdit = true;
                else if (option == "--follow-owned-modal" && !followOwnedModal)
                    followOwnedModal = true;
                else
                    throw new ObservationError("Invalid Windows observer option.");
            }
            if (observing)
            {
                if (offerEdit && !offerActions)
                    throw new ObservationError("Editing requires action references.");
                Write(ObserveWindow(ResolveTarget(target, followOwnedModal), includeImage, offerActions, offerEdit));
            }
            else
            {
                if (args[0] == "--set-text" && !offerEdit)
                    throw new ObservationError("Text replacement is not enabled.");
                var request = ReadActionRequest();
                string kind = args[0] == "--set-text" ? "set_text" : args[0].Substring(2);
                Write(Perform(target, followOwnedModal, kind, offerEdit, request));
            }
            return 0;
        }
        catch (Exception error)
        {
            string diagnostic = error is ObservationError || error is WindowCapture.CaptureError
                ? error.Message : "Could not read the selected window.";
            Console.Error.WriteLine("makc-observe-windows: " + diagnostic);
            return 1;
        }
    }

    private static void Write(object value)
    {
        Console.WriteLine(new JavaScriptSerializer { MaxJsonLength = 1024 * 1024 }.Serialize(value));
    }

    private static int ParsePID(string raw)
    {
        int pid;
        if (!Int32.TryParse(raw, NumberStyles.None, CultureInfo.InvariantCulture, out pid) || pid <= 0)
            throw new ObservationError("The selected process ID is invalid.");
        return pid;
    }

    private static bool ValidTitle(string title)
    {
        return !String.IsNullOrEmpty(title) && title.IndexOf('\0') < 0 && Encoding.UTF8.GetByteCount(title) <= MaxTitleBytes;
    }

    private static List<Target> ListWindows(int pid)
    {
        RequireInteractiveDesktop();
        ulong startedAt = ProcessStart(pid);
        var matches = new List<Target>();
        EnumWindowsProc add = delegate(IntPtr hwnd, IntPtr unused) {
            if (matches.Count == MaxWindows)
                return false;
            string title = WindowTitle(hwnd, pid);
            if (ValidTitle(title))
                matches.Add(new Target { pid = pid, title = title, windowID = WindowID(hwnd), processStartUS = startedAt });
            return true;
        };
        if (!EnumWindows(add, IntPtr.Zero) && matches.Count != MaxWindows)
            throw new ObservationError("Could not enumerate windows in the current desktop.");
        RequireInteractiveDesktop();
        if (ProcessStart(pid) != startedAt)
            throw new ObservationError("The selected process changed.");
        return matches;
    }

    private static object ObserveWindow(Target target, bool includeImage, bool offerActions, bool offerEdit)
    {
        IntPtr hwnd = new IntPtr(unchecked((int)target.windowID));
        CheckTarget(target, hwnd);
        bool startedFocused = ForegroundRoot() == hwnd;
        // Allow a brief foreground handoff only before scanning this HWND.
        // Never activate a window or wait for focus at action dispatch.
        if (offerActions && !startedFocused && target.Owner == null && IsWindowEnabled(hwnd))
        {
            var wait = Stopwatch.StartNew();
            while (wait.ElapsedMilliseconds < FocusGraceMilliseconds && ForegroundRoot() != hwnd)
                System.Threading.Thread.Sleep(20);
            CheckTarget(target, hwnd);
            startedFocused = ForegroundRoot() == hwnd;
        }
        Rect bounds = includeImage || offerActions ? WindowBounds(hwnd) : default(Rect);
        var scan = ReadTree(target, hwnd, bounds, offerActions && startedFocused, offerEdit);
        CheckTarget(target, hwnd);
        WindowCapture.Image image = null;
        if (includeImage)
        {
            image = WindowCapture.Capture(hwnd);
            CheckTarget(target, hwnd);
            if (!bounds.Equals(WindowBounds(hwnd)))
                throw new ObservationError("The selected window moved or resized during observation. Try again.");
        }
        string fingerprint = null;
        bool focused = ForegroundRoot() == hwnd;
        if (offerActions && startedFocused && focused && !scan.Truncated && bounds.Equals(WindowBounds(hwnd)))
        {
            if (!includeImage)
            {
                // There is no intervening frame to reconcile. The action still
                // requires a fresh, complete scan to match this fingerprint.
                fingerprint = scan.Fingerprint();
            }
            else
            {
                var fresh = ReadTree(target, hwnd, bounds, true, offerEdit);
                CheckTarget(target, hwnd);
                focused = ForegroundRoot() == hwnd;
                if (focused && !fresh.Truncated && bounds.Equals(WindowBounds(hwnd)))
                {
                    string freshFingerprint = fresh.Fingerprint();
                    if (freshFingerprint == scan.Fingerprint())
                        fingerprint = freshFingerprint;
                }
            }
        }
        // The last identity check can itself outlive a foreground change.
        CheckTarget(target, hwnd);
        focused = focused && ForegroundRoot() == hwnd;
        if (target.Owner != null && (!startedFocused || !focused))
            throw new ObservationError(ModalChanged);
        if (!focused)
            fingerprint = null;
        return new {
            pid = target.pid, title = target.title, windowID = target.windowID, processStartUS = target.processStartUS,
            observedAt = DateTime.UtcNow.ToString("o", CultureInfo.InvariantCulture),
            focused = focused, owned_modal = target.Owner != null, actionFingerprint = fingerprint,
            tree = new { nodes = scan.Nodes, truncated = scan.Truncated }, image = image
        };
    }

    private static Scan ReadTree(Target target, IntPtr hwnd, Rect bounds, bool offerActions, bool offerEdit)
    {
        AutomationElement root = AutomationElement.FromHandle(hwnd);
        if (root == null || root.Current.ProcessId != target.pid ||
            unchecked((uint)root.Current.NativeWindowHandle) != target.windowID)
            throw new ObservationError("UI Automation did not return the selected window.");
        var scan = new Scan(bounds, offerActions, offerEdit);
        scan.Visit(root.GetUpdatedCache(scan.Properties), target.pid, 0);
        if (scan.Nodes.Count == 0)
            throw new ObservationError("The selected window has no visible accessibility nodes.");
        if (offerActions && offerEdit)
            scan.IdentifyUnlabeledEdit();
        return scan;
    }

    private static Candidate DescribeAction(AutomationElement element, int pid, Rect bounds, bool offerEdit)
    {
        var current = element.Current;
        if (current.ProcessId != pid || !current.IsEnabled || current.IsPassword || current.IsOffscreen)
            return null;
        ControlType type = current.ControlType;
        if (type == ControlType.Document)
            return null;
        string label;
        object pattern;
        string kind;
        double? position = null;
        if (type == ControlType.Edit)
        {
            object isPassword = element.GetCurrentPropertyValue(AutomationElement.IsPasswordProperty, true);
            if (!offerEdit || !Object.Equals(isPassword, false) || !current.IsKeyboardFocusable ||
                !element.TryGetCurrentPattern(ValuePattern.Pattern, out pattern) ||
                !Object.Equals(element.GetCurrentPropertyValue(ValuePattern.IsReadOnlyProperty, true), false))
                return null;
            label = EditLabel(current.LabeledBy, pid);
            kind = "set_text";
        }
        else
        {
            label = current.Name;
            if (!ValidTitle(label))
                label = "";
            if (type == ControlType.Button && label.Length > 0 && element.TryGetCurrentPattern(InvokePattern.Pattern, out pattern))
                kind = "press";
            else if (element.TryGetCurrentPattern(ScrollPattern.Pattern, out pattern) &&
                (position = ScrollPosition((ScrollPattern)pattern)).HasValue)
                kind = "scroll";
            else
                return null;
        }
        System.Windows.Rect entry = current.BoundingRectangle;
        if (entry.IsEmpty || !(entry.Left >= bounds.Left - 2 && entry.Top >= bounds.Top - 2 &&
            entry.Right <= bounds.Right + 2 && entry.Bottom <= bounds.Bottom + 2 && entry.Width > 0 && entry.Height > 0))
            return null;
        int[] runtimeID = element.GetRuntimeId();
        if (runtimeID == null || runtimeID.Length == 0 || runtimeID.Length > 20)
            return null;
        string id = String.Join(":", Array.ConvertAll(runtimeID, n => n.ToString(CultureInfo.InvariantCulture)));
        return new Candidate {
            Element = element, Kind = kind, ID = id, Label = label, Bounds = entry, Position = position, Pattern = pattern,
            KeyboardFocused = kind == "set_text" && label.Length == 0 && current.HasKeyboardFocus
        };
    }

    private static string EditLabel(AutomationElement label, int pid)
    {
        if (label == null)
            return "";
        var current = label.Current;
        if (current.ProcessId != pid || current.IsPassword || current.IsOffscreen || current.ControlType != ControlType.Text)
            return "";
        string name = current.Name;
        return ValidTitle(name) ? name : "";
    }

    private static bool ValidEditText(string text)
    {
        if (text == null || text.Length > MaxTextBytes || text.IndexOf('\0') >= 0 || text.IndexOfAny(LineBreaks) >= 0)
            return false;
        try
        {
            return new UTF8Encoding(false, true).GetByteCount(text) <= MaxTextBytes;
        }
        catch (EncoderFallbackException)
        {
            return false;
        }
    }

    private static double? ScrollPosition(ScrollPattern pattern)
    {
        var current = pattern.Current;
        double percent = current.VerticalScrollPercent;
        return current.VerticallyScrollable && percent >= 0 && percent <= 100 ? (double?)(percent / 100) : null;
    }

    private static ActionRequest ReadActionRequest()
    {
        var data = new byte[MaxActionBytes + 1];
        using (Stream input = Console.OpenStandardInput())
        {
            int total = 0, count;
            while (total < data.Length && (count = input.Read(data, total, data.Length - total)) > 0)
                total += count;
            if (total == 0 || total > MaxActionBytes)
                throw new ObservationError("Invalid Windows action request size.");
            return new JavaScriptSerializer { MaxJsonLength = MaxActionBytes, RecursionLimit = 8 }
                .Deserialize<ActionRequest>(new UTF8Encoding(false, true).GetString(data, 0, total));
        }
    }

    private static bool IsFresh(ActionRequest request)
    {
        long remaining = request.expiresAtMS - DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();
        return remaining > 0 && remaining <= 45000;
    }

    // The managed Win32 Invoke proxy can block on a modal and deliver two
    // BN_CLICKED notifications for one invocation. Select one provider before
    // dispatch; never fall back to another one after attempting a press.
    private static Accessibility.IAccessible ClassicButton(Candidate button, IntPtr window, int pid)
    {
        var current = button.Element.Current;
        if (current.FrameworkId != "Win32" || current.ClassName != "Button")
            return null;

        var hwnd = new IntPtr(current.NativeWindowHandle);
        var className = new StringBuilder(32);
        uint owner;
        if (hwnd == IntPtr.Zero || GetWindowThreadProcessId(hwnd, out owner) == 0 || owner != pid ||
            GetAncestor(hwnd, GaRoot) != window || !IsWindowVisible(hwnd) || !IsWindowEnabled(hwnd) ||
            GetClassName(hwnd, className, className.Capacity) == 0 || className.ToString() != "Button")
            throw new ObservationError("The selected button changed. Observe the window again.");

        const int GwlStyle = -16, BsTypeMask = 15, BsPushButton = 0, BsDefaultPushButton = 1;
        int style = GetWindowLong(hwnd, GwlStyle);
        int type = style & BsTypeMask;
        if (style == 0)
            throw new ObservationError("Could not verify the selected button.");
        if (type != BsPushButton && type != BsDefaultPushButton)
            return null;

        const uint ObjIdClient = 0xfffffffc;
        const int RoleSystemPushButton = 0x2b;
        Guid iid = typeof(Accessibility.IAccessible).GUID;
        Accessibility.IAccessible accessible;
        IntPtr mapped;
        if (AccessibleObjectFromWindow(hwnd, ObjIdClient, ref iid, out accessible) != 0 || accessible == null ||
            !Object.Equals(accessible.get_accRole(0), RoleSystemPushButton) ||
            WindowFromAccessibleObject(accessible, out mapped) != 0 || mapped != hwnd)
            throw new ObservationError("Could not verify the selected accessible button.");
        return accessible;
    }

    private static Candidate PrepareAction(Target target, string kind, bool offerEdit, ActionRequest request,
        out Rect bounds, out Accessibility.IAccessible classic)
    {
        if (request == null || request.windowID != target.windowID || request.processStartUS != target.processStartUS ||
            !String.Equals(request.modalTitle, target.Owner == null ? null : target.title, StringComparison.Ordinal) ||
            String.IsNullOrEmpty(request.elementID) || request.elementID.Length > 256 || !IsFresh(request))
            throw new ObservationError("The selected window or action reference is no longer current.");
        if (kind == "scroll" ? !(request.position >= 0 && request.position <= 1) : request.position.HasValue)
            throw new ObservationError("Invalid Windows action position.");
        if (kind == "set_text" ? !ValidEditText(request.text) : request.text != null)
            throw new ObservationError("Invalid Windows text replacement.");

        IntPtr hwnd = new IntPtr(unchecked((int)target.windowID));
        CheckForeground(target, hwnd);
        bounds = WindowBounds(hwnd);
        Scan scan = ReadTree(target, hwnd, bounds, true, offerEdit);
        Candidate candidate;
        if (scan.Truncated || scan.Fingerprint() != request.fingerprint ||
            !scan.Candidates.TryGetValue(request.elementID, out candidate) || candidate.Kind != kind)
            throw new ObservationError("The accessibility tree or control changed. Observe the window again.");
        classic = kind == "press" ? ClassicButton(candidate, hwnd, target.pid) : null;
        Candidate fresh = DescribeAction(candidate.Element, target.pid, bounds, offerEdit);
        if (!candidate.Matches(fresh) || !bounds.Equals(WindowBounds(hwnd)) || !IsFresh(request))
            throw new ObservationError("The control moved or changed. Observe the window again.");
        CheckForeground(target, hwnd);

        if (candidate.RequireKeyboardFocus && !fresh.Element.Current.HasKeyboardFocus)
            throw new ObservationError("The selected text field lost keyboard focus. Observe the window again.");
        if (!IsFresh(request))
            throw new ObservationError("The selected window or action reference is no longer current.");
        return fresh;
    }

    private static object Perform(Target root, bool followOwnedModal, string kind, bool offerEdit, ActionRequest request)
    {
        Target target;
        Candidate fresh;
        Rect bounds;
        Accessibility.IAccessible classic;
        try
        {
            target = ResolveTarget(root, followOwnedModal);
            fresh = PrepareAction(target, kind, offerEdit, request, out bounds, out classic);
        }
        catch (ObservationError)
        {
            // Only a failed precondition proves that SetValue was never called.
            if (kind != "set_text")
                throw;
            return new { outcome = "not_sent" };
        }

        if (kind == "set_text")
            return SetText(target, new IntPtr(unchecked((int)target.windowID)), bounds, fresh, request.text);

        if (kind == "press")
        {
            try
            {
                if (classic != null)
                    classic.accDoDefaultAction(0);
                else
                    ((InvokePattern)fresh.Pattern).Invoke();
                return new { outcome = "accepted" };
            }
            catch (Exception)
            {
                // A provider error cannot establish whether the action happened.
                return new { outcome = "unknown" };
            }
        }
        var scroll = (ScrollPattern)fresh.Pattern;
        try
        {
            scroll.SetScrollPercent(ScrollPattern.NoScroll, request.position.Value * 100);
        }
        catch (Exception)
        {
            return new { outcome = "unknown" };
        }
        double? position;
        try
        {
            position = ScrollPosition(scroll);
        }
        catch (Exception)
        {
            position = null;
        }
        // Match the server's one percentage point plus one ULP at 1.
        const double tolerance = 0.01 + 2.2204460492503131e-16;
        return new {
            outcome = position.HasValue && Math.Abs(position.Value - request.position.Value) <= tolerance ? "verified" : "unverified",
            position = position
        };
    }

    private static object SetText(Target target, IntPtr hwnd, Rect bounds, Candidate field, string text)
    {
        try
        {
            ((ValuePattern)field.Pattern).SetValue(text);
        }
        catch (Exception)
        {
            return new { outcome = "unknown" };
        }
        try
        {
            CheckForeground(target, hwnd);
            Candidate readback = DescribeAction(field.Element, target.pid, bounds, true);
            // Some providers update the associated label after a successful edit.
            if (field.SameControl(readback) && String.Equals(((ValuePattern)readback.Pattern).Current.Value, text, StringComparison.Ordinal))
                return new { outcome = "verified" };
        }
        catch (Exception)
        {
            // The write returned successfully, but the same field could not be verified.
        }
        return new { outcome = "unverified" };
    }

    // UI Automation can leave a child control in the foreground. Walk only
    // parent links, never ownership: a modal must remain a distinct target.
    private static IntPtr ForegroundRoot()
    {
        IntPtr active = GetForegroundWindow();
        if (active == IntPtr.Zero || !IsWindowVisible(active))
            return IntPtr.Zero;
        IntPtr root = GetAncestor(active, GaRoot);
        if (root == IntPtr.Zero || !IsWindowEnabled(root))
            return IntPtr.Zero;
        uint childPID, rootPID;
        if (active != root && (GetWindowThreadProcessId(active, out childPID) == 0 ||
            GetWindowThreadProcessId(root, out rootPID) == 0 || childPID != rootPID))
            return IntPtr.Zero;
        return root;
    }

    private static void CheckForeground(Target target, IntPtr hwnd)
    {
        CheckTarget(target, hwnd);
        if (ForegroundRoot() != hwnd)
            throw new ObservationError("The selected window is not the foreground window.");
    }

    private const string ModalChanged = "The owned modal dialog changed or is no longer active. Observe the window again.";

    private static void CheckTarget(Target target, IntPtr hwnd)
    {
        RequireInteractiveDesktop();
        if (ProcessStart(target.pid) != target.processStartUS)
            throw new ObservationError("The selected process changed.");
        if (!String.Equals(WindowTitle(hwnd, target.pid), target.title, StringComparison.Ordinal))
            throw new ObservationError("The selected window changed or is no longer visible.");
        if (target.Owner != null)
        {
            IntPtr owner = new IntPtr(unchecked((int)target.Owner.windowID));
            if (!String.Equals(WindowTitle(owner, target.pid), target.Owner.title, StringComparison.Ordinal) ||
                !IsActiveOwnedModal(owner, hwnd))
                throw new ObservationError(ModalChanged);
        }
    }

    private static Target ResolveTarget(Target root, bool followOwnedModal)
    {
        if (!followOwnedModal)
            return root;
        IntPtr owner = new IntPtr(unchecked((int)root.windowID));
        CheckTarget(root, owner);
        IntPtr foreground = ForegroundRoot();
        if (!IsActiveOwnedModal(owner, foreground))
            return root;
        string title = WindowTitle(foreground, root.pid);
        if (!ValidTitle(title))
            return root;
        return new Target {
            Owner = root, pid = root.pid, processStartUS = root.processStartUS,
            windowID = WindowID(foreground), title = title
        };
    }

    private static bool IsActiveOwnedModal(IntPtr owner, IntPtr dialog)
    {
        // Modeless owned windows leave their owner enabled. Never follow indirect ownership.
        return dialog != IntPtr.Zero && dialog != owner && !IsWindowEnabled(owner) &&
            GetWindow(dialog, GwOwner) == owner && ForegroundRoot() == dialog;
    }

    private static uint WindowID(IntPtr hwnd)
    {
        // HWND values shared across processes carry their handle in the low 32 bits.
        return unchecked((uint)hwnd.ToInt64());
    }

    private static string WindowTitle(IntPtr hwnd, int pid)
    {
        uint owner;
        if (GetWindowThreadProcessId(hwnd, out owner) == 0 || owner != pid ||
            GetAncestor(hwnd, GaRoot) != hwnd || !IsWindowVisible(hwnd) || IsIconic(hwnd))
            return null;
        int cloaked;
        if (DwmGetWindowAttribute(hwnd, DwmwaCloaked, out cloaked, sizeof(int)) != 0 || cloaked != 0)
            return null;
        var text = new StringBuilder(MaxTitleBytes + 2);
        int n = GetWindowText(hwnd, text, text.Capacity);
        return n > 0 && n <= MaxTitleBytes ? text.ToString() : null;
    }

    private static ulong ProcessStart(int pid)
    {
        IntPtr process = OpenProcess(QueryLimitedInformation, false, pid);
        if (process == IntPtr.Zero)
            throw new ObservationError("The selected process is unavailable.");
        try
        {
            long created, exited, kernel, user;
            if (!GetProcessTimes(process, out created, out exited, out kernel, out user) ||
                created <= UnixEpochFileTime || exited != 0)
                throw new ObservationError("The selected process is unavailable.");
            return (ulong)((created - UnixEpochFileTime) / 10);
        }
        finally
        {
            CloseHandle(process);
        }
    }

    // The WTSINFOEXW level-1 union is 8-byte aligned on x64 and ARM64.
    // Only read its prefix, not the user or domain names that follow it.
    [StructLayout(LayoutKind.Explicit)]
    private struct SessionInfoPrefix
    {
        [FieldOffset(0)] public uint Level;
        [FieldOffset(12)] public int State;
        [FieldOffset(16)] public int Flags;
    }

    private static bool SessionUnlocked()
    {
        const int CurrentSession = -1, SessionInfoEx = 25, Active = 0, Unlocked = 1;
        IntPtr data;
        int size;
        if (!WTSQuerySessionInformationW(IntPtr.Zero, CurrentSession, SessionInfoEx, out data, out size))
            return false;
        try
        {
            if (data == IntPtr.Zero || size < Marshal.SizeOf(typeof(SessionInfoPrefix)))
                return false;
            var info = (SessionInfoPrefix)Marshal.PtrToStructure(data, typeof(SessionInfoPrefix));
            return info.Level == 1 && info.State == Active && info.Flags == Unlocked;
        }
        finally
        {
            if (data != IntPtr.Zero)
                WTSFreeMemory(data);
        }
    }

    private static void RequireInteractiveDesktop()
    {
        // LockApp can cover a locked session while its input desktop is still Default.
        IntPtr input = OpenInputDesktop(0, false, DesktopReadObjects);
        try
        {
            if (input == IntPtr.Zero || ObjectName(input) != "Default" ||
                ObjectName(GetThreadDesktop(GetCurrentThreadId())) != "Default" ||
                ObjectName(GetProcessWindowStation()) != "WinSta0" || !SessionUnlocked())
                throw new ObservationError("An unlocked interactive Windows desktop is required.");
        }
        finally
        {
            if (input != IntPtr.Zero)
                CloseDesktop(input);
        }
    }

    private static string ObjectName(IntPtr handle)
    {
        var name = new StringBuilder(128);
        int bytes;
        return GetUserObjectInformation(handle, UserObjectName, name, name.Capacity * 2, out bytes)
            ? name.ToString() : "";
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct Rect
    {
        internal int Left, Top, Right, Bottom;
    }

    private static Rect WindowBounds(IntPtr hwnd)
    {
        Rect rect;
        if (DwmGetWindowAttribute(hwnd, DwmwaExtendedFrameBounds, out rect, Marshal.SizeOf(typeof(Rect))) != 0 ||
            rect.Left >= rect.Right || rect.Top >= rect.Bottom)
            throw new ObservationError("Could not verify the bounds of the selected window.");
        return rect;
    }

    private delegate bool EnumWindowsProc(IntPtr hwnd, IntPtr state);
    [DllImport("user32.dll")] private static extern bool EnumWindows(EnumWindowsProc callback, IntPtr state);
    [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint pid);
    [DllImport("user32.dll")] private static extern IntPtr GetAncestor(IntPtr hwnd, uint flags);
    [DllImport("user32.dll")] private static extern IntPtr GetWindow(IntPtr hwnd, uint command);
    [DllImport("user32.dll")] private static extern bool IsWindowEnabled(IntPtr hwnd);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetClassName(IntPtr hwnd, StringBuilder name, int capacity);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetWindowLong(IntPtr hwnd, int index);
    [DllImport("oleacc.dll")] private static extern int AccessibleObjectFromWindow(IntPtr hwnd, uint id, ref Guid iid,
        [MarshalAs(UnmanagedType.Interface)] out Accessibility.IAccessible result);
    [DllImport("oleacc.dll")] private static extern int WindowFromAccessibleObject(Accessibility.IAccessible element, out IntPtr hwnd);
    [DllImport("user32.dll")] private static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll")] private static extern bool IsIconic(IntPtr hwnd);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetWindowText(IntPtr hwnd, StringBuilder text, int limit);
    [DllImport("user32.dll")] private static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] private static extern IntPtr OpenInputDesktop(uint flags, bool inherit, uint access);
    [DllImport("user32.dll")] private static extern IntPtr GetThreadDesktop(uint threadID);
    [DllImport("user32.dll")] private static extern IntPtr GetProcessWindowStation();
    [DllImport("user32.dll")] private static extern bool CloseDesktop(IntPtr desktop);
    [DllImport("wtsapi32.dll", ExactSpelling = true)] private static extern bool WTSQuerySessionInformationW(
        IntPtr server, int session, int infoClass, out IntPtr data, out int size);
    [DllImport("wtsapi32.dll")] private static extern void WTSFreeMemory(IntPtr data);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern bool GetUserObjectInformation(
        IntPtr handle, int index, StringBuilder value, int bytes, out int needed);
    [DllImport("dwmapi.dll")] private static extern int DwmGetWindowAttribute(IntPtr hwnd, int attribute, out int value, int size);
    [DllImport("dwmapi.dll")] private static extern int DwmGetWindowAttribute(IntPtr hwnd, int attribute, out Rect value, int size);
    [DllImport("kernel32.dll")] private static extern uint GetCurrentThreadId();
    [DllImport("kernel32.dll")] private static extern IntPtr OpenProcess(uint access, bool inherit, int pid);
    [DllImport("kernel32.dll")] private static extern bool GetProcessTimes(IntPtr process, out long creation, out long exit,
        out long kernel, out long user);
    [DllImport("kernel32.dll")] private static extern bool CloseHandle(IntPtr handle);
}
