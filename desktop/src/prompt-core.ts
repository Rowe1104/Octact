import type { Preferences, UpdateStatus } from "./bridge/schema.ts";

export type PromptKind = "update" | "auto_check" | "star";

export function nextPrompt(
  prefs: Preferences | undefined,
  update: UpdateStatus | undefined,
  claimed?: Exclude<PromptKind, "update">,
): PromptKind | undefined {
  if (prefs?.activity !== "idle" || prefs.storage_error || !update) return;
  // A deferred or manually discovered update is still visible in Settings.
  // Never fill its place with a lower-priority invitation.
  if (update.state === "available")
    return prefs.auto_check && prefs.update_prompt && update.latest
      ? "update"
      : undefined;
  if (
    ["checking", "downloading", "ready", "waiting", "installing"].includes(
      update.state,
    ) ||
    prefs.update_prompt
  )
    return;
  if (
    !prefs.auto_check &&
    (prefs.auto_check_prompt || claimed === "auto_check")
  )
    return "auto_check";
  if (prefs.star_prompt || claimed === "star") return "star";
}

// Render as text only. Remove Markdown headings, links and control characters.
// Full notes remain available via the native release action.
export function releaseSummary(notes?: string) {
  const lines = notes?.split(/\r?\n/).map((line) => line.trim()) ?? [];
  const text = lines
    .filter((line) => !line.startsWith("#") && !line.startsWith("\x60\x60\x60"))
    .map((line) =>
      line
        .replace(/^[-*+]\s+/, "")
        .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
        .replace(/https?:\/\/\S+|<[^>]*>|[*_\x60]|[\p{Cc}\p{Cf}\uFFFD]/gu, "")
        .trim(),
    )
    .filter(Boolean)
    .join(" ");
  const chars = Array.from(text);
  return chars.length > 120 ? chars.slice(0, 119).join("") + "…" : text;
}
