using System;
using System.Diagnostics;
using System.Drawing;
using System.IO;
using System.Linq;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows.Automation;
using System.Windows.Forms;

internal static class ObserveTest
{
    private sealed class Target
    {
        public int pid { get; set; }
        public uint windowID { get; set; }
        public ulong processStartUS { get; set; }
        public string title { get; set; }
    }

    private sealed class Node
    {
        public string role { get; set; }
        public string label { get; set; }
    }

    private sealed class Tree
    {
        public Node[] nodes { get; set; }
    }

    private sealed class Snapshot
    {
        public int pid { get; set; }
        public uint windowID { get; set; }
        public ulong processStartUS { get; set; }
        public string title { get; set; }
        public bool focused { get; set; }
        public Tree tree { get; set; }
        public CaptureImage image { get; set; }
    }

    private sealed class CaptureImage
    {
        public int width { get; set; }
        public int height { get; set; }
        public string mimeType { get; set; }
        public string data { get; set; }
    }

    private sealed class Result
    {
        internal int Status;
        internal string Output;
        internal string Diagnostic;
    }

    private static readonly string Executable = Assembly.GetExecutingAssembly().Location;
    private static readonly string Observer = Path.Combine(Path.GetDirectoryName(Executable), "makc-observe-windows.exe");
    private static readonly JavaScriptSerializer JSON = new JavaScriptSerializer();
    private const string ButtonName = "Makc fixture button";
    private const string ExpectedText = "Cafe\u0301 \u03bb \U0001f680";
    private const string RelayFileName = "makc-probe-relay.txt";
    private const int RelayLeaseExpired = 2;
    private const int RelayLeaseMilliseconds = 12000;
    private const string RelayKeepalive = "# makc fixture keepalive";
    private const string RelayClose = "# makc fixture close";
    private const string DistractorPrefix = "Makc-Live-Distractor-";
    private static readonly Color Red = Color.FromArgb(220, 34, 39);
    private static readonly Color Blue = Color.FromArgb(35, 40, 220);

    [STAThread]
    private static int Main(string[] args)
    {
        if (args.Length == 2 && args[0] == "--fixture")
        {
            RunFixture(args[1]);
            return 0;
        }
        if (args.Length == 2 && args[0] == "--modal-fixture")
        {
            RunModalFixture(args[1], null);
            return 0;
        }
        if (args.Length == 2 && args[0] == "--classic-modal-fixture")
        {
            Application.EnableVisualStyles();
            var window = new ClassicModalWindow(args[1]);
            Application.Run();
            GC.KeepAlive(window);
            return 0;
        }
        if (args.Length == 3 && args[0] == "--owned-stock-save-fixture")
        {
            RunModalFixture(args[1], args[2]);
            return 0;
        }
        if (args.Length == 3 && args[0] == "--stock-save-dialog")
        {
            Application.EnableVisualStyles();
            using (var dialog = StockSaveDialog(args[1], args[2]))
                dialog.ShowDialog();
            return 0;
        }
        try
        {
            if ((args.Length == 2 || args.Length == 3 && args[2] == "--leased") &&
                (args[0] == "--serve-stock-fixture" || args[0] == "--serve-owned-stock-fixture"))
                return ServeStockFixture(args[1], args[0] == "--serve-owned-stock-fixture", args.Length == 3);
            if (args.Length == 1 && args[0] == "--assert-no-console")
            {
                Require(GetConsoleWindow() == IntPtr.Zero, "A console window is attached to the helper process.");
                return 0;
            }
            if (args.Length == 3 && args[0] == "--inspect-stock-edit")
            {
                InspectStockEdit(Int32.Parse(args[1]), UInt32.Parse(args[2]));
                return 0;
            }
            if (args.Length == 4 && args[0] == "--check-stock-file-name")
            {
                CheckStockFileName(Int32.Parse(args[1]), UInt32.Parse(args[2]), args[3]);
                return 0;
            }
            if (args.Length == 3 && args[0] == "--focus-stock-search")
            {
                FocusStockSearch(Int32.Parse(args[1]), UInt32.Parse(args[2]));
                return 0;
            }
            bool withImage = args.Length == 1 && args[0] == "--with-image";
            if (args.Length != 0 && !withImage)
                throw new InvalidOperationException("Run the observer smoke test with no arguments or --with-image.");
            RunSmoke(withImage);
            return 0;
        }
        catch (Exception error)
        {
            Console.Error.WriteLine("observe-test: " + error.Message);
            return 1;
        }
    }

    private static AutomationElement StockDialogRoot(int pid, uint windowID)
    {
        using (var app = Process.GetProcessById(pid))
            Require(String.Equals(app.MainModule.FileName, Executable, StringComparison.OrdinalIgnoreCase),
                "The diagnostics only attach to the test process.");
        var root = AutomationElement.FromHandle(new IntPtr(unchecked((int)windowID)));
        Require(root.Current.ProcessId == pid && root.Current.Name.StartsWith("Makc Save Test ", StringComparison.Ordinal),
            "The diagnostics only attach to the test save dialog.");
        return root;
    }

    private static void CheckStockFileName(int pid, uint windowID, string expected)
    {
        Require(String.Equals(ReadStockFileName(pid, windowID), expected, StringComparison.Ordinal),
            "The Windows file name control does not have the requested value.");
    }

    private static string ReadStockFileName(int pid, uint windowID)
    {
        var root = StockDialogRoot(pid, windowID);
        var edits = root.FindAll(TreeScope.Descendants, new PropertyCondition(AutomationElement.ControlTypeProperty, ControlType.Edit));
        int matches = 0;
        ValuePattern fileName = null;
        foreach (AutomationElement edit in edits)
        {
            var info = edit.Current;
            var parent = TreeWalker.ControlViewWalker.GetParent(edit);
            if (info.ProcessId != pid || info.ClassName != "Edit" || info.NativeWindowHandle == 0 ||
                info.IsPassword || parent == null || parent.Current.ControlType != ControlType.ComboBox)
                continue;
            object pattern;
            Require(edit.TryGetCurrentPattern(ValuePattern.Pattern, out pattern),
                "The Windows file name control does not provide a value.");
            fileName = (ValuePattern)pattern;
            matches++;
        }
        Require(matches == 1, "The file name control was not identified exactly once.");
        return fileName.Current.Value;
    }

    private static int ServeStockFixture(string token, bool owned, bool leased)
    {
        Require(token.Length > 0 && token.Length <= 32 &&
            token.All(c => (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-'),
            "The relay token must contain 1 to 32 ASCII lowercase letters, digits or hyphens.");
        string title = (owned ? "Makc Owned Relay " : "Makc Save Test ") + token;
        string mode = owned ? "--owned-stock-save-fixture" : "--stock-save-dialog";
        string stage = Path.Combine(Path.GetTempPath(), "makc-relay-" + Guid.NewGuid().ToString("N"));
        string empty = Path.Combine(stage, "empty");
        string selection = Path.Combine(stage, "selection.json");
        Directory.CreateDirectory(empty);
        try
        {
            using (Process fixture = Process.Start(new ProcessStartInfo(Executable,
                mode + " \"" + title + "\" \"" + empty + "\"") {
                    UseShellExecute = true, WindowStyle = ProcessWindowStyle.Normal
                }))
            {
                Require(fixture != null, "Could not start the disposable Save dialog.");
                try
                {
                    Target target = WaitForTarget(fixture, title, 15000);
                    if (ForegroundID() != target.windowID)
                        SetForegroundWindow(new IntPtr(unchecked((int)target.windowID)));
                    var activation = Stopwatch.StartNew();
                    while (ForegroundID() != target.windowID && activation.ElapsedMilliseconds < 1500)
                        Thread.Sleep(25);
                    Require(ForegroundID() == target.windowID, "Windows did not activate the test dialog.");
                    string before = owned ? null : ReadStockFileName(target.pid, target.windowID);
                    Require(!String.Equals(before, RelayFileName, StringComparison.Ordinal),
                        "The disposable dialog already has the probe value.");
                    File.WriteAllText(selection, JSON.Serialize(target), new UTF8Encoding(false));
                    Console.Error.WriteLine(owned ? "makc relay: selected owner in foreground" : "makc relay: selected dialog in foreground");
                    int status = RelayServer(selection, owned, leased);
                    Require(!Directory.EnumerateFileSystemEntries(empty).Any(), "The test dialog must not save files.");
                    if (status == RelayLeaseExpired)
                        return status;
                    if (owned)
                    {
                        var root = AutomationElement.FromHandle(new IntPtr(unchecked((int)target.windowID)));
                        Require(root.Current.ProcessId == target.pid && root.Current.Name == title,
                            "The relay owner changed.");
                        bool canceled = root.FindFirst(TreeScope.Children, new PropertyCondition(
                            AutomationElement.NameProperty, "Save canceled")) != null;
                        Console.Error.WriteLine("makc relay: canceled=" + (canceled ? "yes" : "no") + "; saved_files=0");
                        return canceled ? status : 1;
                    }
                    string after = ReadStockFileName(target.pid, target.windowID);
                    string outcome = String.Equals(after, RelayFileName, StringComparison.Ordinal) ? "verified" :
                        String.Equals(before, after, StringComparison.Ordinal) ? "unchanged" : "unexpected";
                    Console.Error.WriteLine("makc relay: filename=" + outcome + "; saved_files=0");
                    return outcome == "unexpected" ? 1 : status;
                }
                finally
                {
                    Stop(fixture);
                }
            }
        }
        finally
        {
            Directory.Delete(stage, true);
            Console.Error.WriteLine("makc relay: fixture cleaned");
        }
    }

    private static int RelayServer(string selection, bool owned, bool leased)
    {
        string binary = Path.Combine(Path.GetDirectoryName(Executable), "makc-desktop-mcp.exe");
        string flags = "--window-file \"" + selection + "\" --with-screenshot --allow-set-text";
        if (owned)
            flags += " --follow-owned-modal --allow-press";
        var start = new ProcessStartInfo(binary, flags) {
            UseShellExecute = false, CreateNoWindow = true,
            RedirectStandardInput = true, RedirectStandardOutput = true, RedirectStandardError = true
        };
        using (Process server = Process.Start(start))
        {
            Require(server != null, "Could not start the packaged desktop MCP server.");
            try
            {
                var clock = Stopwatch.StartNew();
                long keepaliveAt = 0;
                var input = server.StandardInput.BaseStream;
                var output = Pump(server.StandardOutput.BaseStream, Console.OpenStandardOutput());
                var diagnostic = Pump(server.StandardError.BaseStream, Console.OpenStandardError());
                // Forward bytes directly so an open request stream can receive responses.
                Task.Run(async delegate {
                    try
                    {
                        if (leased)
                            await PumpLeasedInput(Console.OpenStandardInput(), input,
                                delegate { Interlocked.Exchange(ref keepaliveAt, clock.ElapsedMilliseconds); });
                        else
                            await Pump(Console.OpenStandardInput(), input);
                    }
                    catch (IOException) { }
                    catch (ObjectDisposedException) { }
                    finally { input.Dispose(); }
                });
                while (!server.WaitForExit(250))
                {
                    if (leased && clock.ElapsedMilliseconds - Interlocked.Read(ref keepaliveAt) >= RelayLeaseMilliseconds)
                    {
                        Console.Error.WriteLine("makc relay: keepalive expired");
                        return RelayLeaseExpired;
                    }
                    Require(clock.ElapsedMilliseconds < 150000, "The test MCP session exceeded 150 seconds.");
                }
                Require(Task.WaitAll(new[] { output, diagnostic }, 5000), "Could not drain the test MCP output.");
                return server.ExitCode;
            }
            finally
            {
                Stop(server);
            }
        }
    }

    private static async Task PumpLeasedInput(Stream input, Stream output, Action keepalive)
    {
        var encoding = new UTF8Encoding(false, true);
        using (var reader = new StreamReader(input, encoding))
        {
            string line;
            while ((line = await reader.ReadLineAsync()) != null)
            {
                if (line == RelayClose)
                    return;
                if (line == RelayKeepalive)
                {
                    keepalive();
                    continue;
                }
                if (encoding.GetByteCount(line) >= 64 * 1024)
                    throw new IOException("Test relay request exceeds the stdio frame limit.");
                byte[] frame = encoding.GetBytes(line + "\n");
                await output.WriteAsync(frame, 0, frame.Length);
                await output.FlushAsync();
            }
        }
    }

    private static async Task Pump(Stream input, Stream output)
    {
        var buffer = new byte[8192];
        int size;
        while ((size = await input.ReadAsync(buffer, 0, buffer.Length)) != 0)
        {
            await output.WriteAsync(buffer, 0, size);
            await output.FlushAsync();
        }
    }

    private static void FocusStockSearch(int pid, uint windowID)
    {
        var root = StockDialogRoot(pid, windowID);
        var edit = root.FindFirst(TreeScope.Descendants, new AndCondition(
            new PropertyCondition(AutomationElement.ControlTypeProperty, ControlType.Edit),
            new PropertyCondition(AutomationElement.ClassNameProperty, "SearchEditBox")));
        Require(edit != null && edit.Current.ProcessId == pid && !edit.Current.IsPassword,
            "The test dialog search field was not found.");
        edit.SetFocus();
        var clock = Stopwatch.StartNew();
        while (!edit.Current.HasKeyboardFocus && clock.ElapsedMilliseconds < 2000)
            Thread.Sleep(20);
        Require(edit.Current.HasKeyboardFocus, "The test dialog search field did not gain keyboard focus.");
    }

    private static void InspectStockEdit(int pid, uint windowID)
    {
        var root = StockDialogRoot(pid, windowID);
        var edits = root.FindAll(TreeScope.Descendants, new PropertyCondition(AutomationElement.ControlTypeProperty, ControlType.Edit));
        Console.WriteLine("The stock dialog has " + edits.Count + " UIA Edit controls.");
        for (int i = 0; i < Math.Min(edits.Count, 8); i++)
        {
            var element = edits[i];
            var info = element.Current;
            var parent = TreeWalker.ControlViewWalker.GetParent(element);
            object pattern;
            bool hasValue = element.TryGetCurrentPattern(ValuePattern.Pattern, out pattern);
            Console.WriteLine(
                "edit " + i + ": same process=" + (info.ProcessId == pid) +
                ", class=" + info.ClassName + ", parent role=" + (parent == null ? "" : parent.Current.ControlType.ProgrammaticName) +
                ", hwnd=" + (info.NativeWindowHandle != 0) +
                ", enabled=" + info.IsEnabled + ", focusable=" + info.IsKeyboardFocusable +
                ", focused=" + info.HasKeyboardFocus + ", offscreen=" + info.IsOffscreen +
                ", isPassword=" + ReadBoolean(element, AutomationElement.IsPasswordProperty) +
                ", readOnly=" + ReadBoolean(element, ValuePattern.IsReadOnlyProperty) +
                ", valuePattern=" + hasValue + ", labelled=" + (info.LabeledBy != null) +
                ", inside window=" + root.Current.BoundingRectangle.Contains(info.BoundingRectangle));
        }
    }

    private static string ReadBoolean(AutomationElement element, AutomationProperty property)
    {
        object propertyValue = element.GetCurrentPropertyValue(property, true);
        return propertyValue is bool ? propertyValue.ToString() : "not supported";
    }

    private static void RunFixture(string title)
    {
        Application.EnableVisualStyles();
        bool distractor = title.StartsWith(DistractorPrefix, StringComparison.Ordinal);
        using (var form = new Form {
            Text = title, ClientSize = new Size(420, 340), BackColor = distractor ? Blue : Red,
            StartPosition = FormStartPosition.Manual, Location = new Point(100, 100), TopMost = distractor
        })
        {
            var status = new Label { Text = "Fixture ready", Left = 25, Top = 65, Width = 180 };
            int presses = 0;
            var button = new Button { Text = ButtonName, Left = 25, Top = 25, Width = 180 };
            button.Click += (sender, args) => { status.Text = "Fixture press " + (++presses); };
            form.Controls.Add(button);
            form.Controls.Add(status);
            var password = new TextBox {
                AccessibleName = "fixture-secret-label", Text = "fixture-secret-password", UseSystemPasswordChar = true,
                Left = 25, Top = 105, Width = 180
            };
            var edit = new TextBox { Text = "fixture-private-edit-value", Left = 25, Top = 145, Width = 180 };
            var readOnly = new TextBox { Text = "fixture-readonly-value", ReadOnly = true, Left = 230, Top = 25, Width = 150 };
            var disabled = new TextBox { Text = "fixture-disabled-value", Enabled = false, Left = 230, Top = 65, Width = 150 };
            password.TextChanged += (sender, args) => { status.Text = "Fixture password changed"; };
            readOnly.TextChanged += (sender, args) => { status.Text = "Fixture read-only field changed"; };
            disabled.TextChanged += (sender, args) => { status.Text = "Fixture disabled field changed"; };
            edit.TextChanged += (sender, args) => {
                if (password.Text != "fixture-secret-password" || readOnly.Text != "fixture-readonly-value" ||
                    disabled.Text != "fixture-disabled-value")
                    status.Text = "Fixture private control changed";
                else if (String.Equals(edit.Text, ExpectedText, StringComparison.Ordinal))
                    status.Text = "Fixture text exact";
                else if (edit.Text.Length == 0)
                    status.Text = "Fixture text cleared";
                else
                    status.Text = "Fixture text different";
            };
            form.Controls.AddRange(new Control[] { password, edit, readOnly, disabled });
            var rows = new ListBox { Left = 25, Top = 185, Width = 180, Height = 115 };
            for (int i = 1; i <= 25; i++)
                rows.Items.Add("Fixture row " + i);
            form.Controls.Add(rows);
            Application.Run(form);
        }
    }

    private static SaveFileDialog StockSaveDialog(string title, string folder)
    {
        return new SaveFileDialog {
            Title = title, InitialDirectory = folder, RestoreDirectory = true,
            FileName = "makc-probe-initial.txt", Filter = "Text files (*.txt)|*.txt",
            AutoUpgradeEnabled = true
        };
    }

    private static string ShowFixtureDialog(IWin32Window owner, string title)
    {
        using (var dialog = new Form {
            Text = title + " Dialog", ClientSize = new Size(320, 150), StartPosition = FormStartPosition.CenterParent
        })
        {
            var edit = new TextBox { AccessibleName = "Dialog fixture text", Left = 25, Top = 25, Width = 220 };
            var close = new Button { Text = "Close fixture dialog", Left = 25, Top = 70, Width = 180 };
            close.Click += (s, e) => { dialog.Close(); };
            dialog.Controls.AddRange(new Control[] { edit, close });
            dialog.ShowDialog(owner);
            return String.Equals(edit.Text, ExpectedText, StringComparison.Ordinal) ? "Dialog text exact" : "Dialog text different";
        }
    }

    // WinForms Button has a different provider. Use the actual Win32 BUTTON
    // class and count notifications, including reentrant ones during ShowDialog.
    private sealed class ClassicModalWindow : NativeWindow
    {
        private readonly string title;
        private readonly IntPtr open, status;
        private int presses;

        internal ClassicModalWindow(string title)
        {
            this.title = title;
            CreateHandle(new CreateParams {
                Caption = title, Style = 0x10cf0000, X = 100, Y = 100, Width = 520, Height = 250
            });
            open = Child("BUTTON", "Open fixture dialog", 25, 117);
            status = Child("STATIC", "Fixture ready", 85, 118);
        }

        private IntPtr Child(string type, string text, int y, int id)
        {
            const int VisibleChild = 0x50000000;
            var child = CreateWindowEx(0, type, text, VisibleChild, 25, y, 300, 45, Handle, new IntPtr(id),
                IntPtr.Zero, IntPtr.Zero);
            Require(child != IntPtr.Zero, "Could not create the classic fixture control.");
            return child;
        }

        protected override void WndProc(ref Message message)
        {
            const int WmCommand = 0x111, WmDestroy = 2, BnClicked = 0;
            if (message.Msg == WmCommand && open != IntPtr.Zero && message.LParam == open &&
                (message.WParam.ToInt64() >> 16) == BnClicked)
            {
                presses++;
                string result = presses == 1 ? ShowFixtureDialog(this, title) : null;
                SetWindowText(status, presses == 1 ? result : "Repeated open press");
                return;
            }
            if (message.Msg == WmDestroy)
                Application.ExitThread();
            base.WndProc(ref message);
        }

        [DllImport("user32.dll", CharSet = CharSet.Unicode)]
        private static extern IntPtr CreateWindowEx(int exStyle, string type, string caption, int style, int x, int y,
            int width, int height, IntPtr parent, IntPtr id, IntPtr instance, IntPtr param);
        [DllImport("user32.dll", CharSet = CharSet.Unicode)]
        private static extern bool SetWindowText(IntPtr hwnd, string text);
    }

    private static void RunModalFixture(string title, string saveFolder)
    {
        Application.EnableVisualStyles();
        using (var form = new Form { Text = title, ClientSize = new Size(420, 230) })
        {
            var open = new Button { Text = "Open fixture dialog", Left = 25, Top = 25, Width = 180 };
            var status = new Label { Text = "Fixture ready", Left = 25, Top = 65, Width = 250 };
            var draft = new TextBox { AccessibleName = "Draft text", Left = 25, Top = 105, Width = 250 };
            open.Click += (sender, args) => {
                if (saveFolder != null)
                {
                    // The older relay opens the dialog without filling the draft.
                    string before = draft.Text;
                    using (var save = StockSaveDialog("Makc Save Test " + title, saveFolder))
                    {
                        bool canceled = save.ShowDialog(form) == DialogResult.Cancel;
                        if (!canceled)
                            status.Text = "Unexpected save result";
                        else if (before == "" && draft.Text == "")
                            status.Text = "Save canceled";
                        else
                            status.Text = before == "makc unsaved draft" && draft.Text == before
                                ? "Draft intact; save canceled" : "Unexpected draft";
                    }
                    return;
                }
                status.Text = ShowFixtureDialog(form, title);
            };
            form.Controls.AddRange(new Control[] { open, status });
            if (saveFolder != null)
                form.Controls.Add(draft);
            Application.Run(form);
        }
    }

    private static void RunSmoke(bool withImage)
    {
        Require(Observe("--protocol-version") == "makc-observe-windows-protocol 7", "Unexpected observer protocol.");
        string title = "Makc-Live-Test-" + Guid.NewGuid().ToString("N");
        using (Process fixture = Process.Start(new ProcessStartInfo(Executable, "--fixture " + title) {
            UseShellExecute = false
        }))
        {
            if (fixture == null)
                throw new InvalidOperationException("Could not launch the test fixture.");
            try
            {
                Target target = WaitForTarget(fixture, title);
                string args = Args(target.pid, target.windowID, target.processStartUS, target.title);
                string output = Observe(args);
                Snapshot snapshot = JSON.Deserialize<Snapshot>(output);
                Require(snapshot.pid == target.pid && snapshot.title == target.title &&
                    snapshot.windowID == target.windowID && snapshot.processStartUS == target.processStartUS,
                    "The snapshot did not identify the selected window.");
                Require(snapshot.tree.nodes.Length >= 2 && snapshot.tree.nodes.Length <= 128 &&
                    snapshot.tree.nodes.Any(node => node.role == "ControlType.Button" && node.label == ButtonName),
                    "The expected fixture button is absent from the bounded UI Automation tree.");
                Require(!output.Contains("fixture-secret") && !output.Contains("fixture-private-edit-value") &&
                    !output.Contains("fixture-readonly-value") && !output.Contains("fixture-disabled-value"),
                    "The snapshot exposed the password control or edit value.");
                Require(snapshot.image == null, "The default observation returned an image without being asked.");
                AssertRejection(Args(target.pid, target.windowID, target.processStartUS + 1, title), "selected process changed");
                AssertRejection(Args(target.pid, target.windowID + 1, target.processStartUS, title), "selected window changed");
                AssertRejection(Args(target.pid, target.windowID, target.processStartUS, "wrong-title"), "selected window changed");
                if (withImage)
                    VerifyWindowCapture(target);
                Stop(fixture);
                AssertRejection(args, "selected process is unavailable");
                Console.WriteLine("PASS: selected window, " + snapshot.tree.nodes.Length +
                    " UIA nodes, private fields omitted, and stale identity rejected.");
            }
            finally
            {
                Stop(fixture);
            }
        }
    }

    private static void VerifyWindowCapture(Target target)
    {
        string title = DistractorPrefix + Guid.NewGuid().ToString("N");
        using (Process distractor = Process.Start(new ProcessStartInfo(Executable, "--fixture " + title) {
            UseShellExecute = false
        }))
        {
            if (distractor == null)
                throw new InvalidOperationException("Could not launch the second test window.");
            try
            {
                Target top = WaitForTarget(distractor, title);
                var clock = Stopwatch.StartNew();
                while (ForegroundID() != top.windowID && clock.ElapsedMilliseconds < 2000)
                    Thread.Sleep(50);
                Require(ForegroundID() == top.windowID, "The overlapping test window did not get foreground focus.");
                Snapshot selected = JSON.Deserialize<Snapshot>(Observe(Args(target.pid, target.windowID, target.processStartUS, target.title) + " --image"));
                Require(selected.windowID == target.windowID && selected.pid == target.pid && selected.title == target.title &&
                    !selected.focused && selected.tree.nodes.Any(node => node.label == ButtonName),
                    "The image and tree did not bind to the background fixture.");
                AssertColor(selected.image, Red);
                Snapshot foreground = JSON.Deserialize<Snapshot>(Observe(Args(top.pid, top.windowID, top.processStartUS, top.title) + " --image"));
                AssertColor(foreground.image, Blue);
                AssertRejection(Args(target.pid, top.windowID, target.processStartUS, target.title) + " --image", "selected window changed");
                Console.WriteLine("PASS: the background window image is red and the overlapping foreground window image is blue.");
            }
            finally
            {
                Stop(distractor);
            }
        }
    }

    private static void AssertColor(CaptureImage image, Color expected)
    {
        Require(image != null && image.mimeType == "image/jpeg" && !String.IsNullOrEmpty(image.data),
            "The snapshot did not include a JPEG.");
        var bytes = Convert.FromBase64String(image.data);
        using (var stream = new MemoryStream(bytes))
        using (var bitmap = new Bitmap(stream))
        {
            Require(bitmap.Width == image.width && bitmap.Height == image.height &&
                bitmap.Width <= 960 && bitmap.Height <= 960, "The screenshot dimensions are invalid.");
            Color pixel = bitmap.GetPixel(bitmap.Width * 3 / 4, bitmap.Height / 2);
            Require(Math.Abs(pixel.R - expected.R) <= 35 && Math.Abs(pixel.G - expected.G) <= 35 &&
                Math.Abs(pixel.B - expected.B) <= 35, "The screenshot did not contain the expected window color.");
        }
    }

    private static uint ForegroundID()
    {
        return unchecked((uint)GetForegroundWindow().ToInt64());
    }

    [DllImport("user32.dll")] private static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] private static extern bool SetForegroundWindow(IntPtr hwnd);
    [DllImport("kernel32.dll")] private static extern IntPtr GetConsoleWindow();

    private static Target WaitForTarget(Process fixture, string title, int timeoutMilliseconds = 6000)
    {
        var clock = Stopwatch.StartNew();
        while (clock.ElapsedMilliseconds < timeoutMilliseconds)
        {
            if (fixture.HasExited)
                throw new InvalidOperationException("The fixture exited before showing a window: " + fixture.ExitCode);
            int pid = fixture.Id;
            Target[] targets = JSON.Deserialize<Target[]>(Observe("--list-windows --pid " + pid));
            Target match = targets.SingleOrDefault(target => target.pid == pid && target.title == title);
            if (match != null)
                return match;
            Thread.Sleep(150);
        }
        fixture.Refresh();
        throw new InvalidOperationException("The selected fixture window did not appear. Main window present: " +
            (fixture.MainWindowHandle != IntPtr.Zero) + ".");
    }

    private static string Args(int pid, uint id, ulong start, string title)
    {
        // All names supplied here are the fixture's ASCII token or a fixed test token.
        return "--observe --pid " + pid + " --window-id " + id + " --process-start " + start + " --title " + title;
    }

    private static string Observe(string args)
    {
        Result result = RunObserver(args);
        Require(result.Status == 0 && result.Diagnostic == "", "Observer failed: " + result.Diagnostic);
        return result.Output;
    }

    private static void AssertRejection(string args, string message)
    {
        Result result = RunObserver(args);
        Require(result.Status == 1 && result.Output == "" && result.Diagnostic.Contains(message),
            "Expected a rejection without a snapshot: " + message + ". Got: " + result.Diagnostic);
    }

    private static Result RunObserver(string args)
    {
        var start = new ProcessStartInfo(Observer, args) {
            UseShellExecute = false, CreateNoWindow = true, RedirectStandardOutput = true, RedirectStandardError = true,
            StandardOutputEncoding = Encoding.UTF8, StandardErrorEncoding = Encoding.UTF8
        };
        using (Process process = Process.Start(start))
        {
            if (process == null)
                throw new InvalidOperationException("Could not start the observer.");
            var output = process.StandardOutput.ReadToEndAsync();
            var diagnostic = process.StandardError.ReadToEndAsync();
            if (!process.WaitForExit(10000))
            {
                Stop(process);
                throw new InvalidOperationException("The observer exceeded the test timeout.");
            }
            return new Result {
                Status = process.ExitCode, Output = output.GetAwaiter().GetResult().Trim(),
                Diagnostic = diagnostic.GetAwaiter().GetResult().Trim()
            };
        }
    }

    private static void Stop(Process child)
    {
        if (!child.HasExited)
        {
            child.Kill();
            child.WaitForExit();
        }
    }

    private static void Require(bool condition, string message)
    {
        if (!condition)
            throw new InvalidOperationException(message);
    }
}
