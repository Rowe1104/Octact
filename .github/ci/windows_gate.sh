set -eo pipefail
mkdir -p dist
export TMPDIR="$RUNNER_TEMP"
if [[ "$PACKAGE_RESULT" != success ]]; then
  python -u -B packaging/windows_tray_probe.py | tee dist/tray-control.log
  exit 1
fi
.desktop-env/Scripts/python.exe -u -B packaging/test_desktop.py --windows-ci | tee dist/smoke.log
test -s dist/tray-control.log && test -s dist/smoke.log || exit 1
archive="dist/Octact-desktop-windows-$GOARCH.zip"
case "$(tr -d '\r' < "$GITHUB_OUTPUT")" in
  mode=desktop)
    test -s "$archive"
    test -s dist/window-ready.png
    test -s dist/window-paused.png ;;
  mode=refusal)
    test "$OCTACT_ARM_GATE" = true
    test ! -e "$archive"
    test ! -e dist/window-ready.png
    test ! -e dist/window-paused.png ;;
  *) exit 1 ;;
esac
