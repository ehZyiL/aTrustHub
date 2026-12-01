#!/usr/bin/env python3
"""Launch an actual Linux bundle and require a mapped window and clean GUI exit.

Requires an X11/XWayland display, xprop and libX11; no root or VPN access.
The temporary profile disables reconnect and updates. Simple mode uses a
temporary loopback proxy port; full mode disables that listener.
"""

import argparse
import ctypes as C
import ctypes.util
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import tempfile
import time


class WindowAttributes(C.Structure):
    _fields_ = [
        ("x", C.c_int), ("y", C.c_int), ("width", C.c_int), ("height", C.c_int),
        ("border_width", C.c_int), ("depth", C.c_int), ("visual", C.c_void_p),
        ("root", C.c_ulong), ("window_class", C.c_int), ("bit_gravity", C.c_int),
        ("win_gravity", C.c_int), ("backing_store", C.c_int),
        ("backing_planes", C.c_ulong), ("backing_pixel", C.c_ulong),
        ("save_under", C.c_int), ("colormap", C.c_ulong),
        ("map_installed", C.c_int), ("map_state", C.c_int),
        ("all_event_masks", C.c_long), ("your_event_mask", C.c_long),
        ("do_not_propagate_mask", C.c_long), ("override_redirect", C.c_int),
        ("screen", C.c_void_p),
    ]


class ClientMessage(C.Structure):
    _fields_ = [
        ("type", C.c_int), ("serial", C.c_ulong), ("send_event", C.c_int),
        ("display", C.c_void_p), ("window", C.c_ulong),
        ("message_type", C.c_ulong), ("format", C.c_int),
        ("data", C.c_long * 5),
    ]


class XEvent(C.Union):
    _fields_ = [("message", ClientMessage), ("pad", C.c_long * 24)]


def xprop(*args):
    return subprocess.run(["xprop", *args], check=True, capture_output=True,
                          text=True, timeout=2).stdout


def window_for_pid(pid):
    for window in re.findall(r"0x[0-9a-f]+", xprop("-root", "_NET_CLIENT_LIST")):
        match = re.search(r"= (\d+)", xprop("-id", window, "_NET_WM_PID"))
        if match and int(match.group(1)) == pid:
            return int(window, 16)
    return None


def bind(x, name, result, *args):
    fn = getattr(x, name)
    fn.restype, fn.argtypes = result, list(args)
    return fn


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bundle", type=Path)
    parser.add_argument("--timeout", type=float, default=10)
    parser.add_argument("--mode", choices=("simple", "full"), default="simple")
    args = parser.parse_args()
    executable = args.bundle.resolve() / "connect-hub"
    if not executable.is_file():
        parser.error("bundle must contain connect-hub")
    if not os.environ.get("DISPLAY"):
        parser.error("an X11/XWayland display is required; this is not a headless test")
    x = C.CDLL(ctypes.util.find_library("X11"))
    open_display = bind(x, "XOpenDisplay", C.c_void_p, C.c_char_p)
    close_display = bind(x, "XCloseDisplay", C.c_int, C.c_void_p)
    attributes = bind(x, "XGetWindowAttributes", C.c_int, C.c_void_p,
                      C.c_ulong, C.POINTER(WindowAttributes))
    atom = bind(x, "XInternAtom", C.c_ulong, C.c_void_p, C.c_char_p, C.c_int)
    send = bind(x, "XSendEvent", C.c_int, C.c_void_p, C.c_ulong, C.c_int,
                C.c_long, C.POINTER(XEvent))
    flush = bind(x, "XFlush", C.c_int, C.c_void_p)
    display = open_display(None)
    if not display:
        parser.error("cannot open X11/XWayland display")
    try:
        with tempfile.TemporaryDirectory(prefix="connect-hub-native-startup-") as temporary:
            root = Path(temporary)
            runtime, profile = root / "runtime", root / "profile"
            runtime.mkdir(mode=0o700)
            profile.mkdir(mode=0o700)
            with socket.socket() as reservation:
                reservation.bind(("127.0.0.1", 0))
                proxy_port = reservation.getsockname()[1]
            (profile / "config.json").write_text(json.dumps({
                "version": 1, "points": [], "settings": {
                    "listenHost": "127.0.0.1", "aggregatePort": proxy_port,
                    "aggregateEnabled": False,
                    "autoReconnect": False, "autoCheckUpdate": False,
                    "quitOnClose": True, "captureMode": "off", "simpleMode": args.mode == "simple",
                },
            }), encoding="utf-8")
            env = os.environ.copy()
            env.update(CONNECT_HUB_HOME=str(profile), EASYCONNECT_HOME=str(profile),
                       EASYCONNECT_LOG=str(profile / "app.log"),
                       XDG_CONFIG_HOME=str(root / "config"), XDG_RUNTIME_DIR=str(runtime),
                       GDK_BACKEND="x11")
            # Test the executable's defaults, not a launcher's workaround.
            env.pop("GIO_USE_VFS", None)
            with (root / "launch.log").open("wb") as output:
                process = subprocess.Popen([str(executable)], cwd=root, env=env,
                                           stdout=output, stderr=subprocess.STDOUT)
                try:
                    started = time.monotonic()
                    window = None
                    geometry = WindowAttributes()
                    while time.monotonic() - started < args.timeout:
                        if process.poll() is not None:
                            raise RuntimeError(f"exited before displaying a window: {process.returncode}")
                        window = window_for_pid(process.pid)
                        if window and attributes(display, window, C.byref(geometry)):
                            if geometry.map_state == 2 and geometry.width >= 720 and geometry.height >= 520:
                                break
                        time.sleep(0.1)
                    else:
                        raise RuntimeError("main window was not mapped before startup timeout")
                    print(f"PASS mapped native window {geometry.width}x{geometry.height} "
                          f"in {time.monotonic() - started:.2f}s", flush=True)
                    event = XEvent()
                    event.message.type = 33  # ClientMessage
                    event.message.display = display
                    event.message.window = window
                    event.message.message_type = atom(display, b"WM_PROTOCOLS", 0)
                    event.message.format = 32
                    event.message.data[0] = atom(display, b"WM_DELETE_WINDOW", 0)
                    send(display, window, 0, 0, C.byref(event))
                    flush(display)
                    if process.wait(timeout=6) != 0:
                        raise RuntimeError("normal window close did not exit successfully")
                    print("PASS normal GUI close and exit 0", flush=True)
                    configuration = json.loads((profile / "config.json").read_text())
                    if configuration["settings"]["aggregatePort"] != proxy_port:
                        raise RuntimeError("application changed the isolated proxy port")
                finally:
                    if process.poll() is None:
                        # Only our temporary, offline test process; never user instances.
                        process.kill()
                        process.wait()
    finally:
        close_display(display)


if __name__ == "__main__":
    main()
