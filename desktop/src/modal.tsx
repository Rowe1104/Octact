import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Tool, type ModalData } from "./common.tsx";
import type { Management } from "./bridge/schema.ts";

export function Modal({
  spec,
  close,
  submit,
  safety,
}: {
  spec: ModalData;
  close: () => void;
  submit: (r: Management) => void;
  safety: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const [scopes, setScopes] = useState(
    spec.edit?.peer.scopes.filter((s) => spec.edit?.maximum.includes(s)) ?? [],
  );
  useLayoutEffect(() => {
    const dialog = ref.current!;
    const opener = document.activeElement;
    dialog.showModal();
    dialog.querySelector<HTMLButtonElement>("[aria-label=关闭]")?.focus();
    return () => {
      dialog.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);
  const { edit } = spec;
  const request: Management | undefined = edit
    ? {
        op: "requestGrant",
        args: { id: edit.peer.id, generation: edit.peer.generation, scopes },
      }
    : spec.request;
  return (
    <dialog
      ref={ref}
      className={spec.tray ? "tray" : undefined}
      aria-labelledby="modal-title"
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing || e.key !== "Tab") return;
        const focusable = Array.from(
          e.currentTarget.querySelectorAll<HTMLElement>(
            "button:enabled,input:enabled,textarea:enabled",
          ),
        );
        const first = focusable[0],
          last = focusable[focusable.length - 1];
        if (e.shiftKey && document.activeElement === first) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault();
          first.focus();
        }
      }}
    >
      <div className="bar">
        {safety}
        <span className="grow" />
        <Tool id="close" title="关闭" onClick={close} />
      </div>
      <div className="inside">
        <h1 id="modal-title">{spec.title}</h1>
        <div className="section">
          {spec.body}
          {edit && (
            <fieldset>
              <legend>申请作用域</legend>
              {edit.maximum.map((scope) => (
                <label key={scope} className="flex mono">
                  <input
                    type="checkbox"
                    checked={scopes.includes(scope)}
                    onChange={(e) =>
                      setScopes(
                        e.target.checked
                          ? [...scopes, scope]
                          : scopes.filter((s) => s !== scope),
                      )
                    }
                  />
                  {scope}
                </label>
              ))}
              {!scopes.length && <p className="warn">至少选择一项权限</p>}
            </fieldset>
          )}
        </div>
        <div className="actions">
          <button onClick={close}>{request ? "取消" : "返回"}</button>
          {request && (
            <button
              className={spec.danger ? "stop" : "primary"}
              disabled={!!edit && !scopes.length}
              onClick={() => submit(request)}
            >
              {spec.action ?? "申请确认"}
            </button>
          )}
        </div>
      </div>
    </dialog>
  );
}
