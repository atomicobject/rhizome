#!/usr/bin/env bash
# Runs app-instances.sh against a throwaway background app with its own bundle
# identifier, so it never touches an installed Rhizome. Linux runs
# app-instances-linux_test.sh instead.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"

echo "Dev signing selects the first Developer ID fingerprint even when names repeat"
identities='
  1) AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA "Apple Development: Example"
  2) BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB "Developer ID Application: Example (ABCDEFGHIJ)"
  3) CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC "Developer ID Application: Example (ABCDEFGHIJ)"
     3 valid identities found'
identity="$(awk -f "$here/dev-signing-identity.awk" <<<"$identities")"
[[ "$identity" == BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB ]]

if [[ "$(uname)" == Linux ]]; then
  exec "$here/app-instances-linux_test.sh"
fi
if [[ "$(uname)" != Darwin ]]; then
  echo "app-instances_test: skipped (macOS and Linux only)"
  exit 0
fi
python3 -I "$here/app-instances-vaults_test.py"
# shellcheck source=app-instances.sh
source "$here/app-instances.sh"
APP_QUIT_SECONDS=2
APP_TERM_SECONDS=1

tmp="$(cd "$(mktemp -d)" && pwd -P)"
bundle_id="com.atomicobject.rhizome.app-instances-test.$$"
socket="$(single_instance_socket "$bundle_id")"
installed="$tmp/Applications/Fake.app"
stray="$tmp/build/Fake.app"
lsregister=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
cleanup() {
  if [[ -n "${terminal:-}" ]]; then kill "$terminal" 2>/dev/null || true; fi
  # shellcheck disable=SC2046
  kill -KILL $(app_pids "$bundle_id" "$installed") $(app_pids "$bundle_id" "$stray") $(cat "$installed.runtime" "$stray.runtime" 2>/dev/null) 2>/dev/null || true
  "$lsregister" -u "$installed" "$stray" 2>/dev/null || true
  rm -rf "${tmp:?}" "$socket"
}
trap cleanup EXIT
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

echo "launched_pids excludes exited processes from a platform snapshot"
(
  (exit 0) &
  exited=$!
  wait "$exited"
  # A snapshot can outlive its process while another copy remains alive.
  osascript() { printf '%s\n' "$exited" "$$"; }
  pids="$(launched_pids "$bundle_id")"
  [[ "$pids" == "$$" ]] || fail "expected only live PID $$, got: $pids"
)

# A windowless app that writes <bundle>.quit when it quits normally;
# --stubborn refuses to quit and ignores SIGTERM; --runtime starts a process
# from outside the bundle, as the app starts a runtime from a development rzm,
# and writes its PID to <bundle>.runtime.
cat >"$tmp/fake.swift" <<'SWIFT'
import AppKit
if CommandLine.arguments.dropFirst().first == "start" {
  Thread.sleep(forTimeInterval: 600)
  exit(0)
}
let stubborn = CommandLine.arguments.contains("--stubborn")
if stubborn { signal(SIGTERM, SIG_IGN) }
if CommandLine.arguments.contains("--runtime") {
  let runtime = Process()
  runtime.executableURL = URL(fileURLWithPath: "/bin/sleep")
  runtime.arguments = ["600"]
  try! runtime.run()
  FileManager.default.createFile(atPath: Bundle.main.bundlePath + ".runtime", contents: Data("\(runtime.processIdentifier)".utf8))
}
final class Delegate: NSObject, NSApplicationDelegate {
  func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
    if stubborn { return .terminateCancel }
    FileManager.default.createFile(atPath: Bundle.main.bundlePath + ".quit", contents: nil)
    return .terminateNow
  }
}
let delegate = Delegate()
NSApplication.shared.delegate = delegate
NSApplication.shared.setActivationPolicy(.accessory)
NSApplication.shared.run()
SWIFT
swiftc -o "$tmp/fake" "$tmp/fake.swift"
for app in "$installed" "$stray"; do
  mkdir -p "$app/Contents/MacOS"
  cp "$tmp/fake" "$app/Contents/MacOS/fake"
  cat >"$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$bundle_id</string>
<key>CFBundleExecutable</key><string>fake</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>
PLIST
done

wait_launched() {
  for _ in $(seq 1 50); do
    [[ "$(launched_pids "$bundle_id" | wc -l | tr -d ' ')" == "$1" ]] && return 0
    sleep 0.2
  done
  fail "expected $1 running copies"
}
assert_stopped() {
  [[ -z "$(app_pids "$bundle_id" "$installed")" ]] || fail "copies still running: $(app_pids "$bundle_id" "$installed")"
}

echo "stop_app quits a copy outside the install path and the socket holder"
open -n "$installed"
open -n "$stray"
nc -lU "$socket" &
listener=$!
wait_launched 2
stop_app "$bundle_id" "$installed"
assert_stopped
! kill -0 "$listener" 2>/dev/null || fail "the socket holder is still running"
[[ -e "$installed.quit" && -e "$stray.quit" ]] || fail "a copy was stopped without a normal quit"

echo "stop_app kills a copy that refuses to quit and ignores SIGTERM"
open -n "$stray" --args --stubborn
wait_launched 1
output="$(stop_app "$bundle_id" "$installed" 2>&1)" || fail "stop_app failed: $output"
[[ "$output" == *"did not stop; killing"* ]] || fail "no forced-kill message in: $output"
assert_stopped

for app in "$installed" "$stray"; do
  echo "stop_app stops a runtime $(basename "$(dirname "$app")")/Fake.app started from outside its bundle, after the app quit"
  open -n "$app" --args --runtime
  wait_launched 1
  for _ in $(seq 1 50); do [[ -s "$app.runtime" ]] && break; sleep 0.2; done
  runtime="$(cat "$app.runtime")"
  quit_launched "$bundle_id"
  wait_launched 0
  kill -0 "$runtime" 2>/dev/null || fail "the runtime exited with the app"
  stop_app "$bundle_id" "$installed" >/dev/null
  ! kill -0 "$runtime" 2>/dev/null || fail "the runtime $runtime is still running"
  assert_stopped
done

echo "stop_app leaves a terminal running the bundled rzm"
cp "$tmp/fake" "$installed/Contents/MacOS/rzm"
"$installed/Contents/MacOS/rzm" start &
terminal=$!
open "$installed"
wait_launched 1
stop_app "$bundle_id" "$installed"
assert_stopped
kill -0 "$terminal" 2>/dev/null || fail "stop_app killed the terminal's rzm"
kill "$terminal"
wait "$terminal" || true
unset terminal

echo "verify_app accepts the installed copy"
open "$installed"
verify_app "$bundle_id" "$installed" >/dev/null || fail "verify_app rejected the installed copy"
stop_app "$bundle_id" "$installed" >/dev/null

echo "verify_app rejects a copy running from elsewhere"
open -n "$stray"
# Once the stray copy is up, a few checks show verify_app never accepts it.
wait_launched 1
if APP_VERIFY_POLLS=5 verify_app "$bundle_id" "$installed" 2>/dev/null; then fail "verify_app accepted the stray copy"; fi
stop_app "$bundle_id" "$installed" >/dev/null
assert_stopped
echo "app-instances_test: ok"
