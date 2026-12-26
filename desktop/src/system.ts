// Display only. The native bridge and search retain their original OS values.
export function systemName(os: string) {
  switch (os) {
    case "darwin":
      return "macOS";
    case "windows":
      return "Windows";
    case "linux":
      return "Linux";
    default:
      return os;
  }
}
