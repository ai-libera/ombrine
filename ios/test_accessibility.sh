#!/bin/sh
# Use a dedicated, booted simulator and a Debug simulator build.
set -eu
: "${SIM_UDID:?set SIM_UDID to a dedicated booted simulator}"
app=${APP_PATH:-$(dirname "$0")/out/build/iphonesimulator/Ombrine.app}
id=org.ombrine.browser
xcrun simctl install "$SIM_UDID" "$app"
trap 'xcrun simctl terminate "$SIM_UDID" "$id" || true' EXIT
python3 - "$SIM_UDID" "$id" "$(dirname "$0")" <<'PY'
import http.server, os, subprocess, sys, threading

class Page(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = (b'<meta name="viewport" content="width=device-width">'
                b'<button>AX Save</button><a href="#help">AX Help</a>'
                b'<br><input aria-label="AX Name"><br><input type=password aria-label="AX Pass" value="Secret999">')
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def setup(self):
        self.request.settimeout(2)
        super().setup()

device, bundle, project = sys.argv[1:]
def sim(command, *args):
    return subprocess.check_output(["xcrun", "simctl", command, device, bundle, *args],
                                   timeout=30, text=True).strip()

with http.server.HTTPServer(("127.0.0.1", 0), Page) as server:
    server.timeout = 0.25
    port = str(server.server_port)
    os.environ["SIMCTL_CHILD_OMBRINE_AX_PORT"] = port
    threading.Thread(target=server.serve_forever, daemon=True).start()
    sim("launch")
    subprocess.run(["xcodebuild", "-project", project + "/Ombrine.xcodeproj",
                    "-scheme", "BrowserUITests", "-destination", "id=" + device,
                    "-derivedDataPath", project + "/out/uitests",
                    "-parallel-testing-enabled", "NO", "test"], check=True, timeout=360)
