using System;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Runtime.InteropServices.WindowsRuntime;
using System.Threading;
using Windows.Foundation;
using Windows.Graphics;
using Windows.Graphics.Capture;
using Windows.Graphics.DirectX;
using Windows.Graphics.DirectX.Direct3D11;
using Windows.Graphics.Imaging;
using Windows.Storage.Streams;

internal static class WindowCapture
{
    private const int MaxSide = 960;
    private const int MaxBytes = 512 * 1024;
    private const int MaxCaptureSide = 4096;
    private const uint D3D11CreateDeviceBgraSupport = 0x20;
    private const uint D3D11SdkVersion = 7;

    internal sealed class Image
    {
        public int width { get; set; }
        public int height { get; set; }
        public string mimeType { get; set; }
        public string data { get; set; }
    }

    internal sealed class CaptureError : Exception
    {
        internal CaptureError(string message) : base(message) { }
    }

    internal static Image Capture(IntPtr hwnd)
    {
        try
        {
            if (!GraphicsCaptureSession.IsSupported())
                throw new CaptureError("Windows Graphics Capture is unavailable on this desktop.");
            GraphicsCaptureItem item = CreateItem(hwnd);
            SizeInt32 size = item.Size;
            if (!ValidSize(size))
                throw new CaptureError("The selected window is outside the capture size limit.");

            using (IDirect3DDevice device = CreateDevice())
            using (var frames = Direct3D11CaptureFramePool.CreateFreeThreaded(
                device, DirectXPixelFormat.B8G8R8A8UIntNormalized, 1, size))
            using (GraphicsCaptureSession session = frames.CreateCaptureSession(item))
            using (var timeout = new CancellationTokenSource(3500))
            {
                session.IsCursorCaptureEnabled = false;
                session.StartCapture();
                var clock = Stopwatch.StartNew();
                while (clock.ElapsedMilliseconds < 1800)
                {
                    using (Direct3D11CaptureFrame frame = frames.TryGetNextFrame())
                    {
                        if (frame == null)
                        {
                            Thread.Sleep(15);
                            continue;
                        }
                        if (!SameSize(size, frame.ContentSize) || !SameSize(size, item.Size))
                            throw new CaptureError("The selected window resized during capture. Observe it again.");
                        var copy = SoftwareBitmap.CreateCopyFromSurfaceAsync(frame.Surface, BitmapAlphaMode.Ignore);
                        Wait(copy, timeout.Token);
                        using (SoftwareBitmap bitmap = copy.GetResults())
                        {
                            if (bitmap.PixelWidth != size.Width || bitmap.PixelHeight != size.Height)
                                throw new CaptureError("The capture surface does not match the selected window.");
                            Image image = Encode(bitmap, timeout.Token);
                            if (!SameSize(size, item.Size))
                                throw new CaptureError("The selected window resized during capture. Observe it again.");
                            return image;
                        }
                    }
                }
                throw new CaptureError("Windows Graphics Capture did not return a frame for the selected window.");
            }
        }
        catch (OperationCanceledException)
        {
            throw new CaptureError("Windows Graphics Capture timed out.");
        }
        catch (Exception error)
        {
            if (error is CaptureError)
                throw;
            throw new CaptureError("Windows Graphics Capture could not capture the selected window.");
        }
    }

    private static Image Encode(SoftwareBitmap bitmap, CancellationToken token)
    {
        using (var stream = new InMemoryRandomAccessStream())
        {
            var create = BitmapEncoder.CreateAsync(BitmapEncoder.JpegEncoderId, stream);
            Wait(create, token);
            BitmapEncoder encoder = create.GetResults();
            encoder.SetSoftwareBitmap(bitmap);
            int width = bitmap.PixelWidth;
            int height = bitmap.PixelHeight;
            int longest = Math.Max(width, height);
            if (longest > MaxSide)
            {
                width = Math.Max(1, width * MaxSide / longest);
                height = Math.Max(1, height * MaxSide / longest);
                encoder.BitmapTransform.ScaledWidth = (uint)width;
                encoder.BitmapTransform.ScaledHeight = (uint)height;
                encoder.BitmapTransform.InterpolationMode = BitmapInterpolationMode.Fant;
            }
            encoder.IsThumbnailGenerated = false;
            var flush = encoder.FlushAsync();
            Wait(flush, token);
            flush.GetResults();
            if (stream.Size == 0 || stream.Size > MaxBytes)
                throw new CaptureError("The selected window image exceeds the size limit.");
            using (var reader = new DataReader(stream.GetInputStreamAt(0)))
            {
                var bytes = new byte[(int)stream.Size];
                var load = reader.LoadAsync((uint)bytes.Length);
                Wait(load, token);
                if (load.GetResults() != bytes.Length)
                    throw new CaptureError("The selected window image is incomplete.");
                reader.ReadBytes(bytes);
                return new Image { width = width, height = height, mimeType = "image/jpeg", data = Convert.ToBase64String(bytes) };
            }
        }
    }

    private static void Wait(IAsyncInfo operation, CancellationToken token)
    {
        while (operation.Status == AsyncStatus.Started)
        {
            if (token.IsCancellationRequested)
            {
                operation.Cancel();
                token.ThrowIfCancellationRequested();
            }
            Thread.Sleep(10);
        }
    }

    private static bool ValidSize(SizeInt32 size)
    {
        return size.Width > 0 && size.Height > 0 && size.Width <= MaxCaptureSide && size.Height <= MaxCaptureSide;
    }

    private static bool SameSize(SizeInt32 a, SizeInt32 b)
    {
        return a.Width == b.Width && a.Height == b.Height;
    }

    private static GraphicsCaptureItem CreateItem(IntPtr hwnd)
    {
        var activation = WindowsRuntimeMarshal.GetActivationFactory(typeof(GraphicsCaptureItem));
        var interop = (IGraphicsCaptureItemInterop)activation;
        var iid = new Guid("79C3F95B-31F7-4EC2-A464-632EF5D30760"); // IGraphicsCaptureItem
        IntPtr result = interop.CreateForWindow(hwnd, ref iid);
        try
        {
            return (GraphicsCaptureItem)Marshal.GetObjectForIUnknown(result);
        }
        finally
        {
            Marshal.Release(result);
        }
    }

    private static IDirect3DDevice CreateDevice()
    {
        IntPtr d3d, dxgi = IntPtr.Zero, result = IntPtr.Zero;
        int hr = D3D11CreateDevice(IntPtr.Zero, 1, IntPtr.Zero, D3D11CreateDeviceBgraSupport,
            IntPtr.Zero, 0, D3D11SdkVersion, out d3d, IntPtr.Zero, IntPtr.Zero);
        Marshal.ThrowExceptionForHR(hr);
        try
        {
            var iid = new Guid("54EC77FA-1377-44E6-8C32-88FD5F44C84C"); // IDXGIDevice
            Marshal.ThrowExceptionForHR(Marshal.QueryInterface(d3d, ref iid, out dxgi));
            Marshal.ThrowExceptionForHR(CreateDirect3D11DeviceFromDXGIDevice(dxgi, out result));
            return (IDirect3DDevice)Marshal.GetObjectForIUnknown(result);
        }
        finally
        {
            if (result != IntPtr.Zero)
                Marshal.Release(result);
            if (dxgi != IntPtr.Zero)
                Marshal.Release(dxgi);
            Marshal.Release(d3d);
        }
    }

    [ComImport, Guid("3628E81B-3CAC-4C60-B7F4-23CE0E0C3356"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    private interface IGraphicsCaptureItemInterop
    {
        IntPtr CreateForWindow(IntPtr hwnd, ref Guid iid);
    }

    [DllImport("d3d11.dll")]
    private static extern int D3D11CreateDevice(IntPtr adapter, int driverType, IntPtr software, uint flags,
        IntPtr featureLevels, uint levelCount, uint sdkVersion, out IntPtr device, IntPtr featureLevel, IntPtr context);

    [DllImport("d3d11.dll")]
    private static extern int CreateDirect3D11DeviceFromDXGIDevice(IntPtr dxgi, out IntPtr device);
}
