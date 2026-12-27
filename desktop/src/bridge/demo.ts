import * as v from "valibot";
import {
  operations,
  validate,
  type AuditEntry,
  type Peer,
  type Machine,
  type Op,
  type Request,
  type Args,
  type Result,
} from "./schema.ts";
import { reader } from "./audit.ts";

const subject = (n: number) =>
  "sub_" + (0x72cd8a7b0000 + n).toString(16).padStart(16, "0");
function machine(
  name: string,
  os: string,
  n: number,
  latency: number | null,
  state = "OK",
): Machine {
  return {
    name,
    os,
    endpoint: "10.24.8." + n + ":7680",
    subject: subject(n),
    latency,
    state,
    allowed: state !== "ERR_TARGET_DENIED",
    scopes: n === 12 ? ["readonly", "exec", "sync"] : ["readonly"],
  };
}
function peer(name: string, n: number): Peer {
  return {
    id: "device-" + n,
    name,
    scopes: ["readonly"],
    generation: n,
    fingerprint:
      "DEMO-" + name.toUpperCase() + "-0123456789ABCDEF0123456789ABCDEF",
  };
}
function sample(i: number, now: number): AuditEntry {
  const n = i % 5;
  return {
    utc: new Date(now - 60000 * Math.floor(i / 3)).toISOString(),
    seq: 240 - i,
    direction: n === 1 ? "local" : n === 2 ? "inbound" : "outbound",
    subject: subject(n === 3 ? 16 : 12 + (n % 3)),
    method: [
      "node.status",
      "admin.policy",
      "log.tail",
      "gui.capture",
      "sync.apply",
    ][n],
    result: [
      "OK",
      "OK",
      "OK",
      "ERR_OS_PERMISSION_REQUIRED",
      "ERR_PATH_PROTECTED",
    ][n],
    duration: 4 + (i % 40),
    request_id:
      "0194b1e8-8f2a-7d3c-9c12-" + (240 - i).toString().padStart(12, "0"),
  };
}

export function demo() {
  const now = Date.now();
  const rows = Array.from({ length: 240 }, (_, i) => sample(i, now));
  const search = reader([rows.slice(0, 101), rows.slice(101)]);
  const nodes = [
    machine("build-win", "Windows 11 · amd64", 12, 12),
    machine("edge-arm", "Linux · arm64", 23, 19, "ERR_HEADLESS_DISPLAY"),
    machine("studio-mac", "macOS · arm64", 16, 8, "ERR_OS_PERMISSION_REQUIRED"),
    machine("qa-win", "Windows 11 · amd64", 31, 26, "ERR_DESKTOP_LOCKED"),
    machine("lab-linux", "Linux · amd64", 40, null, "ERR_NODE_UNREACHABLE"),
    machine("bench-b", "Linux · amd64", 41, null, "ERR_TARGET_DENIED"),
    machine("design-mac", "macOS · arm64", 42, null, "ERR_REMOTE_PAUSED"),
  ];
  const self: Result<"readIdentity"> = {
    indicator: true,
    name: "desk-01",
    os: "Windows",
    enabled: false,
    paused: false,
    listen: null,
    active: null,
  };
  let peers = [peer("review-mac", 3), peer("ci-linux", 4)];
  let pending: Result<"listPending"> = [];
  let serial = 10;
  function dispatch(r: Request) {
    pending = pending.filter((p) => Date.parse(p.expires_at) > Date.now());
    switch (r.op) {
      case "waitApplication":
      case "applicationShown":
        return true;
      case "readIdentity":
        return {
          ...self,
          valid: true,
          audit: true,
          maximum: ["readonly", "sync"],
          pending: pending[0]?.id ?? "",
          application: pending[0] ?? null,
        };
      case "listNodes":
        return nodes;
      case "listPeers":
        return peers;
      case "listPending":
        return pending;
      case "readAudit":
        return r.args.export ? { panel: "closed" } : search(r.args);
      case "previewPolicy":
        return {
          path: "D:/Octact/config/policy.yaml",
          generation: 8,
          targets: nodes.filter((n) => n.allowed).map((n) => n.name),
          maximum: ["readonly", "sync"],
          protected: [
            "**/*.db",
            "**/*.db-wal",
            "**/*.db-shm",
            "**/*.sqlite",
            "**/*.sqlite3",
            "**/settings/**",
            "**/.env",
            "**/.env.*",
          ],
          programs: ["D:/Lab/Tools/report.exe"],
          read: ["D:/Lab/Logs"],
          write: ["D:/Lab/Release"],
        };
      case "runDoctor":
      case "readStatus": {
        const node = nodes.find((n) => n.name === r.args.target);
        if (!node?.allowed) throw Error("ERR_TARGET_DENIED");
        if (!node.latency || self.paused)
          throw Error(self.paused ? "ERR_REMOTE_PAUSED" : node.state);
        const state = node.state;
        if (r.op === "runDoctor") return { tcp: "skipped", freeGiB: 84, state };
        return {
          state,
          history: Array.from(
            { length: 30 },
            (_, i) =>
              (node.latency ?? 0) +
              (i === 29
                ? 0
                : Math.round(3 * Math.sin(i * 2.4)) + (i % 11 === 5 ? 9 : 0)),
          ),
        };
      }
      case "pause":
        self.paused = true;
        const temporary = nodes.findIndex((n) => n.temporary);
        if (temporary >= 0) nodes.splice(temporary, 1);
        if (self.network) {
          self.network = "";
          self.session = null;
          self.enabled = false;
          self.listen = null;
        }

        self.active = null;
        pending = [];
        return { paused: true };
      case "requestResume":
        self.paused = false;
        break;
      case "requestServe":
        self.enabled = r.args.enabled;
        self.listen = self.enabled ? "10.24.8.10:7680" : null;
        if (!self.enabled) {
          self.network = "";
          self.session = null;
          pending = [];
          self.active = null;
        }
        break;
      case "requestCancelConnect":
        if (self.network === "paired") {
          const i = nodes.findIndex((n) => n.temporary);
          if (i >= 0) nodes.splice(i, 1);
          self.network = "";
          self.session = null;
        }
        break;
      case "requestInvite":
        if (r.args.mode && !self.paused) {
          self.enabled = true;
          self.network = r.args.mode;
          self.session = {
            expires_at: new Date(Date.now() + 300000).toISOString(),
          };
          self.listen = "10.24.8.10:7680";
        }
        if (!self.enabled || self.paused || pending.length)
          throw Error("ERR_BUSY");
        pending = [
          {
            id: "pending-" + ++serial,
            name: "guest-" + serial,
            scopes: ["readonly"],
            expires_at: new Date(Date.now() + 300000).toISOString(),
          },
        ];
        break;
      case "requestApprove":
      case "requestReject": {
        const p = pending.find((p) => p.id === r.args.id);
        if (!p) throw Error("ERR_PAIR_EXPIRED");
        if (r.op === "requestReject" && self.network) {
          self.network = "";
          self.session = null;
          self.enabled = false;
          self.listen = null;
        }
        if (r.op === "requestApprove") {
          if (peers.length >= 64) throw Error("ERR_LIMIT");
          if (self.network === "lan" || self.network === "cross") {
            self.session = {
              peer: p.name,
              connected: true,
              mode: self.network,
            };
          } else peers.push(peer(p.name, serial));
        }
        pending = [];
        break;
      }
      case "requestGrant":
      case "requestRevoke": {
        const p = peers.find((p) => p.id === r.args.id);
        if (!p || p.generation !== r.args.generation)
          throw Error("ERR_REQUEST_CONFLICT");
        if (self.active?.source === p.name) self.active = null;
        if (r.op === "requestGrant") {
          p.generation++;
          p.scopes = r.args.scopes;
        } else peers = peers.filter((item) => item !== p);
        break;
      }
      case "requestFingerprint":
      case "requestRoute":
        throw Error("ERR_UNAVAILABLE");
      case "requestForget": {
        const i = nodes.findIndex((n) => n.name === r.args.target);
        if (i < 0) throw Error("ERR_TARGET_DENIED");
        nodes.splice(i, 1);
        break;
      }
      case "requestPair":
        if (nodes.length >= 64) throw Error("ERR_LIMIT");
        if (r.args.temporary) {
          const name = "bench-" + ++serial;
          nodes.push({
            ...machine(name, "Linux", 50 + serial, 18),
            temporary: true,
          });
          self.network = "paired";
          self.session = { peer: name, connected: true, mode: "lan" };
          break;
        }
        nodes.push(
          machine(
            "bench-" + ++serial,
            "Linux · arm64",
            50 + serial,
            null,
            "ERR_TARGET_DENIED",
          ),
        );
        break;
      case "requestPolicy":
        break;
      case "requestUpdate":
        throw Error("ERR_UNAVAILABLE");
    }
    return { panel: "closed" };
  }
  async function call<K extends Op>(op: K, args: Args<K>): Promise<Result<K>> {
    validate({ op, args });
    return v.parse(
      operations[op][1],
      dispatch({ op, args } as Request),
    ) as Result<K>;
  }
  function simulate(id: string) {
    const p = peers.find((p) => p.id === id);
    if (self.enabled && !self.paused && p)
      self.active = self.active ? null : { source: p.name, action: "log.tail" };
  }
  return { call, simulate };
}
