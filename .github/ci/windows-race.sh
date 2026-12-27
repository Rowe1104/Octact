set -eo pipefail
mkdir -p dist
python -B packaging/test_windows_race.py
python -u -B packaging/windows_race.py | tee dist/windows-race.log
