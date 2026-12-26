package runtime

const initialPolicy = `version: 1
server:
  enabled: false
  listen: "127.0.0.1:7680"
  private_networks_only: true
  allow_public: false
default_scopes: [readonly]
inbound_max_scopes: [readonly]
local_scopes: [readonly]
outbound_targets: []
fs:
  allowed_read_roots: []
  allowed_write_roots: []
  protected_globs:
    - "**/*.db"
    - "**/*.db-wal"
    - "**/*.db-shm"
    - "**/*.sqlite"
    - "**/*.sqlite3"
    - "**/settings/**"
    - "**/.env"
    - "**/.env.*"
exec:
  allowed_programs: []
  denied_patterns:
    - '(?i)rm\s+-rf\s+/(\s|$)'
    - '(?i)format\s+[a-z]:'
    - '(?i)mkfs\.'
  allow_shell: false
  allow_pty: false
  timeout_max_sec: 300
  max_output_bytes: 524288
gui:
  allow_input: false
  max_screenshot_edge: 1280
  default_jpeg_quality: 78
  block_when_local_user_active_ms: 3000
doctor:
  allowed_endpoints: []
tunnel:
  allowed_destinations: []
audit:
  enabled: true
  retain_days: 30
  rotate_bytes: 10485760
  max_files: 10
`
