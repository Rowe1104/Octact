#!/usr/bin/env bash
# Run only inside a disposable hosted runner, never alter global userns sysctls.
set -euo pipefail
probe() {
  /usr/bin/bwrap --unshare-user --unshare-pid --die-with-parent \
    --ro-bind /usr /usr --symlink usr/lib /lib --symlink usr/lib64 /lib64 \
    --proc /proc --dev /dev /usr/bin/true
}

if [[ -v WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS ]]; then
  echo "Refusing WebKit sandbox override" >&2
  exit 1
fi
if probe; then
  echo "Bubblewrap user namespace probe passed"
else
  # Ubuntu 24.04 restricts capabilities in unprivileged user namespaces.
  # Add only a named /usr/bin/bwrap profile in the live policy, without
  # overwriting a pre-existing profile or modifying files under /etc.
  [[ ${GITHUB_ACTIONS:-} == true && ${OCTACT_RUNNER:-} == github-hosted ]]
  [[ $(< /proc/sys/kernel/apparmor_restrict_unprivileged_userns) == 1 ]]
  [[ $(readlink -f /usr/bin/bwrap) == /usr/bin/bwrap ]]
  profile=$(mktemp "$RUNNER_TEMP/octact-bwrap.XXXXXX")
  cat > "$profile" <<'PROFILE'
abi <abi/4.0>,
include <tunables/global>
profile octact-ci-bwrap /usr/bin/bwrap flags=(unconfined) {
    userns,
}
PROFILE
  sudo apparmor_parser -K -a "$profile"
  trap 'sudo apparmor_parser -K -R "$profile"' EXIT
  probe
  echo "Bubblewrap user namespace probe passed with temporary executable profile"
fi

LIBGL_ALWAYS_SOFTWARE=1 GSK_RENDERER=cairo dbus-run-session -- xvfb-run -a -s "-screen 0 1400x950x24 -nolisten tcp" \
  "$1" -u -B packaging/test_desktop.py
