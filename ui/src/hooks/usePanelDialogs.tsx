import { useCallback, useRef, useState } from "react";

type DialogMode = "info" | "confirm";

type DialogState = {
  mode: DialogMode;
  title: string;
  message: string;
};

export function usePanelDialogs() {
  const [dialog, setDialog] = useState<DialogState | null>(null);
  const resolverRef = useRef<((result: boolean) => void) | null>(null);

  const closeDialog = useCallback((result: boolean) => {
    setDialog(null);
    if (resolverRef.current) {
      const resolve = resolverRef.current;
      resolverRef.current = null;
      resolve(result);
    }
  }, []);

  const showConfirmDialog = useCallback((message: string, title = "Confirm"): Promise<boolean> => {
    return new Promise<boolean>((resolve) => {
      resolverRef.current = resolve;
      setDialog({ mode: "confirm", title, message });
    });
  }, []);

  const showInfoDialog = useCallback((message: string, title = "Info"): Promise<void> => {
    return new Promise<void>((resolve) => {
      resolverRef.current = () => resolve();
      setDialog({ mode: "info", title, message });
    });
  }, []);

  const dialogElement = dialog ? (
    <div className="modal-overlay" onClick={() => closeDialog(dialog.mode === "info")}>
      <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
        <div className="modal-header">
          <h3>{dialog.title}</h3>
        </div>
        <div className="modal-body">
          <div className="secret-box">{dialog.message}</div>
        </div>
        <div className="actions">
          {dialog.mode === "confirm" ? (
            <>
              <button className="btn btn-secondary" type="button" onClick={() => closeDialog(false)}>
                Cancel
              </button>
              <button className="btn btn-primary" type="button" onClick={() => closeDialog(true)}>
                OK
              </button>
            </>
          ) : (
            <button className="btn btn-primary" type="button" onClick={() => closeDialog(true)}>
              OK
            </button>
          )}
        </div>
      </section>
    </div>
  ) : null;

  return {
    showConfirmDialog,
    showInfoDialog,
    dialogElement,
    isDialogOpen: dialog !== null
  };
}
