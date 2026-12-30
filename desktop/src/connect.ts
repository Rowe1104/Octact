import { checkSetup, type Integration, type Result } from "./bridge/schema.ts";
export type Client = Integration["clients"][number];
export type Operation = "configure" | "skills" | "remove";
export type Outcome = {
  client: Client;
  backup?: string;
  error?: unknown;
  unknown?: boolean;
};
export function eligible(c: Client) {
  return c.detected && !c.error && !c.mcp_installed;
}

export function verify(c: Client, operation: Operation, latest?: Integration) {
  const after = latest?.clients.find((item) => item.id === c.id);
  return (
    !!after &&
    !after.error &&
    after.config_path === c.config_path &&
    after.skills_dir === c.skills_dir &&
    (operation === "remove"
      ? !after.mcp_installed && !after.can_remove_skills
      : after.mcp_installed && after.skills_installed)
  );
}

// Serialize writes because separate clients may share the same Skills directory.
// A transport or malformed response cannot prove whether a write happened.
export async function configure(
  clients: Client[],
  operation: Operation,
  apply: (client: Client) => Promise<Result<"setup_apply">>,
  progress: (client: Client, index: number, completed: Outcome[]) => void,
) {
  const completed: Outcome[] = [];
  for (const [i, client] of clients.entries()) {
    progress(client, i, [...completed]);
    let response;
    try {
      response = await apply(client);
      checkSetup(response, client.id, operation !== "remove");
      completed.push({ client, backup: response.results[0].backup_path });
    } catch (error) {
      const item = response?.results[0];
      if (
        response?.results.length === 1 &&
        item?.id === client.id &&
        item.agent === client.id &&
        item.error
      ) {
        completed.push({
          client,
          backup: item.backup_path,
          error: new Error(item.error),
        });
      } else {
        completed.push({ client, error, unknown: true });
        break;
      }
    }
  }
  return completed;
}
