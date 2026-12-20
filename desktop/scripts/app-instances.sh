# Finds, stops, and checks the running copies of an installed desktop app on
# macOS or Linux. Sourced by install-dev.sh; app-instances_test.sh runs it
# against a throwaway app.
#
# Each function takes the app's identifier and its install location: the .app
# bundle on macOS, or on Linux the directory holding the app's executables.
# Messages name the app APP_LABEL, which defaults to the bundle's name.
#
# A Tauri app with the single-instance plugin hands a new launch to whichever
# process holds its single-instance socket (macOS) or D-Bus name (Linux), then
# exits. Several copies can share one identifier (the installed app, a
# checkout's build output, a copy in the Trash), so replacing an app means
# stopping every copy, not only the one at the install path.

APP_QUIT_SECONDS="${APP_QUIT_SECONDS:-10}"
# Whole seconds stop_app waits after SIGTERM before SIGKILL.
APP_TERM_SECONDS="${APP_TERM_SECONDS:-5}"
# 0.2-second checks verify_app makes before it gives up.
APP_VERIFY_POLLS="${APP_VERIFY_POLLS:-50}"
APP_OS="${APP_OS:-$(uname -s)}"

app_label() {
  echo "${APP_LABEL:-$(basename "$1" .app)}"
}

# The directory the app's own executables, sidecars included, run from.
app_exec_dir() {
  if [[ "$APP_OS" == Darwin ]]; then echo "$1/Contents/MacOS"; else echo "$1"; fi
}

# The tauri-plugin-single-instance socket for an identifier (macOS).
single_instance_socket() {
  echo "/tmp/${1//[.-]/_}_si.sock"
}

# The PID holding the single-instance socket (macOS) or the plugin's D-Bus
# name, <identifier>.SingleInstance, on the session bus (Linux).
instance_holders() {
  if [[ "$APP_OS" == Darwin ]]; then
    lsof -t "$(single_instance_socket "$1")" 2>/dev/null || true
  else
    # busctl fails while no process holds the name, as when the app is starting.
    busctl --user call org.freedesktop.DBus /org/freedesktop/DBus org.freedesktop.DBus \
      GetConnectionUnixProcessID s "$1.SingleInstance" 2>/dev/null | awk '$1 == "u" { print $2 }' || true
  fi
}

# PIDs of the copies the platform knows as launched apps: LaunchServices by
# bundle identifier on macOS, the single-instance holder on Linux.
launched_pids() {
  local pid
  if [[ "$APP_OS" != Darwin ]]; then
    instance_holders "$1"
    return
  fi
  osascript -l JavaScript -e 'function run(argv) {
    ObjC.import("AppKit");
    return ObjC.unwrap($.NSRunningApplication.runningApplicationsWithBundleIdentifier(argv[0]))
      .map((app) => app.processIdentifier).join("\n");
  }' "$1" | awk '/^[0-9]+$/' | while read -r pid; do
    # LaunchServices can still list a process after wait_exited observes its exit.
    if kill -0 "$pid" 2>/dev/null; then echo "$pid"; fi
  done
}

# The executable a PID runs, followed on macOS by its arguments. A Linux
# executable replaced on disk reads as "<path> (deleted)".
pid_executable() {
  if [[ "$APP_OS" == Darwin ]]; then
    ps -o command= -p "$1" 2>/dev/null || true
  else
    readlink "/proc/$1/exe" 2>/dev/null || true
  fi
}

# A terminal can invoke the same rzm. App companions use desktop-bridge or
# the exact serve command the runtime spawner builds in pkg/app/runtime/spawn.go.
linux_app_rzm() {
  local command flag
  {
    IFS= read -r -d '' _ && IFS= read -r -d '' command || return 1
    [[ "$command" == desktop-bridge ]] && return 0
    [[ "$command" == serve ]] &&
      IFS= read -r -d '' flag && [[ "$flag" == --headless ]] &&
      IFS= read -r -d '' flag && [[ "$flag" == --vault ]]
  } 2>/dev/null <"/proc/$1/cmdline"
}

# PIDs of processes running an executable from directory $1. A terminal running
# the bundled rzm is not an app instance or sidecar.
pids_running_from() {
  local dir="$1" exe pid command
  if [[ "$APP_OS" == Darwin ]]; then
    ps -wwaxo pid=,command= | while read -r pid command; do
      [[ "$command" == "$dir/"* ]] || continue
      case "$command" in
        "$dir/rzm desktop-bridge "*|"$dir/rzm serve --headless --vault "*) ;;
        "$dir/rzm"|"$dir/rzm "*) continue ;;
      esac
      echo "$pid"
    done
    return
  fi
  for exe in /proc/[0-9]*/exe; do
    pid="${exe#/proc/}"
    pid="${pid%/exe}"
    command="$(readlink "$exe" 2>/dev/null)" || continue
    [[ "$command" == "$dir/"* ]] || continue
    case "$command" in
      "$dir/rzm"|"$dir/rzm (deleted)") linux_app_rzm "$pid" || continue ;;
    esac
    echo "$pid"
  done
  return 0
}

# PIDs of processes macOS holds a copy of the app responsible for (macOS only):
# the copy at bundle $2, or any bundle whose identifier is $1, such as a build
# output copy. The app's headless runtimes are among them even when their rzm
# lives outside the bundle, as with rhizome.devBinaryDir. They keep that
# responsibility after the app quits, and their privacy prompts then name the
# replaced bundle wherever it went, such as "Rhizome Dev 11-41-25-811" in the
# Trash. System services working for the app, such as WebKit's, are left to
# macOS. responsibility_get_responsible_for_pid is private libquarantine API;
# without it this fails, and stop_app refuses to report the app stopped.
pids_responsible_to() {
  [[ "$APP_OS" == Darwin ]] || return 0
  ps -axo pid=,comm= | awk '$2 !~ /^\/System\// { print $1 }' | /usr/bin/python3 -I -c '
import ctypes, functools, plistlib, sys
get = ctypes.CDLL("/usr/lib/system/libquarantine.dylib").responsibility_get_responsible_for_pid
bundle_id, prefix = sys.argv[1], sys.argv[2].encode() + b"/Contents/MacOS/"

@functools.cache
def ours(path):
    if path.startswith(prefix):
        return True
    end = path.find(b".app/Contents/MacOS/")
    try:
        with open(path[:end + 4] + b"/Contents/Info.plist", "rb") as info:
            return end >= 0 and plistlib.load(info).get("CFBundleIdentifier") == bundle_id
    except Exception:
        return False

for line in sys.stdin:
    pid, rpid, uid = int(line), ctypes.c_int(), ctypes.c_uint64()
    path = ctypes.create_string_buffer(4096)
    size = ctypes.c_size_t(len(path))
    if get(pid, ctypes.byref(rpid), ctypes.byref(uid), ctypes.byref(size), path) == 0 and ours(path.value):
        print(pid)
' "$1" "$2"
}

# PIDs of every running copy: the launched copies, whatever holds the
# single-instance socket or name, anything still running from the app's
# executable directory, such as rzm sidecars, and the processes macOS holds the
# app responsible for, such as runtimes it started.
app_pids() {
  local bundle_id="$1" bundle="$2"
  {
    launched_pids "$bundle_id" || true
    instance_holders "$bundle_id"
    pids_running_from "$(app_exec_dir "$bundle")"
    pids_responsible_to "$bundle_id" "$bundle"
  } | awk '/^[0-9]+$/' | sort -un
}

# Waits up to $1 seconds for the remaining PIDs to exit.
wait_exited() {
  local seconds="$1" pid
  shift
  for _ in $(seq 0 $((seconds * 5))); do
    for pid in "$@"; do
      if kill -0 "$pid" 2>/dev/null; then
        sleep 0.2
        continue 2
      fi
    done
    return 0
  done
  return 1
}

# Asks the launched copies to quit the way the platform does: a normal quit,
# which lets each copy save its window session, on macOS; SIGTERM on Linux,
# where the window session is already saved as windows change.
quit_launched() {
  local bundle_id="$1"
  if [[ "$APP_OS" == Darwin ]]; then
    osascript -l JavaScript -e 'function run(argv) {
      ObjC.import("AppKit");
      ObjC.unwrap($.NSRunningApplication.runningApplicationsWithBundleIdentifier(argv[0]))
        .forEach((app) => app.terminate);
    }' "$bundle_id" >/dev/null || true
  else
    # shellcheck disable=SC2046 # one PID per word
    kill -TERM $(launched_pids "$bundle_id") 2>/dev/null || true
  fi
}

# Quits every running copy and returns once they have all exited. Copies that
# do not quit within APP_QUIT_SECONDS get SIGTERM, then after APP_TERM_SECONDS
# SIGKILL.
stop_app() {
  local bundle_id="$1" bundle="$2" name pids
  name="$(app_label "$bundle")"
  if ! pids_responsible_to "$bundle_id" "$bundle" >/dev/null; then
    echo "Cannot list the processes macOS holds $name responsible for, so its runtimes may outlive it." >&2
    return 1
  fi
  pids="$(app_pids "$bundle_id" "$bundle")"
  [[ -n "$pids" ]] || return 0
  echo "Quitting ${name}…"
  quit_launched "$bundle_id"
  # shellcheck disable=SC2046 # one PID per word
  wait_exited "$APP_QUIT_SECONDS" $(launched_pids "$bundle_id") || true

  pids="$(app_pids "$bundle_id" "$bundle")"
  [[ -n "$pids" ]] || return 0
  # shellcheck disable=SC2086
  echo "Stopping $name processes that are still running:" $pids
  # shellcheck disable=SC2086
  kill -TERM $pids 2>/dev/null || true
  # shellcheck disable=SC2086
  wait_exited "$APP_TERM_SECONDS" $pids && return 0

  # shellcheck disable=SC2086
  echo "$name did not stop; killing" $pids >&2
  # shellcheck disable=SC2086
  kill -KILL $pids 2>/dev/null || true
  # shellcheck disable=SC2086
  if ! wait_exited 5 $pids; then
    echo "$name is still running after SIGKILL (PIDs: $pids)." >&2
    return 1
  fi
}

# Waits until exactly one copy is running and it runs from $bundle, and fails
# when another copy is running or holds the single-instance socket or name.
verify_app() {
  local bundle_id="$1" bundle="$2" name dir launched holders
  name="$(app_label "$bundle")"
  dir="$(app_exec_dir "$bundle")"
  for _ in $(seq 1 "$APP_VERIFY_POLLS"); do
    sleep 0.2
    launched="$(launched_pids "$bundle_id")"
    holders="$(instance_holders "$bundle_id")"
    [[ -n "$launched" && "$launched" != *$'\n'* ]] || continue
    if [[ "$(pid_executable "$launched")" == "$dir/"* && ( -z "$holders" || "$holders" == "$launched" ) ]]; then
      echo "$name is running from $bundle (PID $launched)."
      return 0
    fi
  done
  echo "$name did not start from $bundle. Running copies:" >&2
  for launched in $(launched_pids "$bundle_id") $holders; do
    echo "$launched $(pid_executable "$launched")" >&2
  done
  return 1
}

# Verify the live vault runtimes for the windows the Dev app restores.
verify_restored_vaults() {
  local bundle_id="$1" installed="$2" data_dir
  if [[ "$APP_OS" == Darwin ]]; then
    data_dir="$HOME/Library/Application Support/$bundle_id"
  else
    data_dir="${XDG_DATA_HOME:-$HOME/.local/share}/$bundle_id"
  fi
  node "$(dirname "${BASH_SOURCE[0]}")/verify-restored-vaults.mjs" \
    "${APP_DATA_DIR:-${RHIZOME_DESKTOP_DATA_DIR:-$data_dir}}" "$(app_exec_dir "$installed")/rzm" \
    "${APP_VAULT_VERIFY_SECONDS:-18}" "$APP_OS" "$bundle_id"
}
