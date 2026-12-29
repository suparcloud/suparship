import "./ComponentDrawer.css";
import { EditorVisibility } from "./EditorVisibility";
import { useContext, useEffect, useRef, useState, type ReactNode } from "react";

/** Non-modal inspector: the component list remains usable behind it. */
export function ComponentDrawer({
  open,
  title,
  onClose,
  children,
  service = false,
  context = "Component workspace",
  description = "Drafts stay here when you close the drawer. Save to publish.",
}: {
  open: boolean;
  title: string;
  onClose: () => void;
  children: ReactNode;
  service?: boolean;
  context?: string;
  description?: string;
}) {
  const visible = useContext(EditorVisibility);
  open = open && visible;
  const [width, setWidth] = useState(760);
  const [wide, setWide] = useState(false);
  const panel = useRef<HTMLElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    if (!open) return;
    const trigger = document.activeElement as HTMLElement | null;
    panel.current?.focus();
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) {
        event.preventDefault();
        close.current();
      }
    };
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("keydown", escape);
      trigger?.focus();
    };
  }, [open]);
  return (
    <aside
      ref={panel}
      hidden={!open}
      role="dialog"
      aria-modal="false"
      aria-label={title}
      tabIndex={-1}
      className={`component-inspector ${service ? (wide ? "service-inspector wide" : "service-inspector") : ""} fixed inset-y-3 right-3 z-40 flex max-w-[calc(100vw-1.5rem)] flex-col overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-[0_16px_64px_-12px_rgba(15,42,58,0.28)] outline-none `}
      style={{
        display: open ? undefined : "none",
        width: wide
          ? "calc(100vw - 1.5rem)"
          : `min(${width}px, calc(100vw - 1.5rem))`,
      }}
    >
      <div
        role="separator"
        aria-label={service ? "Resize service configuration" : "Resize component drawer"}
        aria-orientation="vertical"
        aria-valuenow={width}
        aria-valuemin={360}
        aria-valuemax={1600}
        tabIndex={0}
        className="absolute inset-y-0 left-0 z-10 w-1.5 cursor-col-resize hover:bg-cyan-200 focus:bg-cyan-200"
        onPointerDown={(e) => {
          setWide(false);
          e.currentTarget.setPointerCapture(e.pointerId);
        }}
        onPointerMove={(e) => {
          if (e.currentTarget.hasPointerCapture(e.pointerId))
            setWidth(
              Math.max(360, Math.min(1600, window.innerWidth - e.clientX - 12)),
            );
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
            e.preventDefault();
            setWide(false);
            setWidth((w) =>
              Math.max(
                360,
                Math.min(1600, w + (e.key === "ArrowLeft" ? 32 : -32)),
              ),
            );
          }
        }}
      />

      <header className="flex flex-wrap shrink-0 items-center justify-between gap-3 border-b border-gray-100 bg-gradient-to-r from-white to-cyan-50/60 px-6 py-5">
        <div className="min-w-0 flex-[1_1_15rem] [overflow-wrap:anywhere]">
          <span className="inspector-kicker">{context}</span>
          <h2 className="text-lg font-semibold tracking-tight text-gray-900">{title}</h2>
          {description && <p className="mt-1 text-xs text-gray-500">
            {description}
          </p>}
        </div>
        <div className="ml-auto flex shrink-0 gap-2 whitespace-nowrap">
          <button
            type="button"
            onClick={() => setWide(!wide)}
            className="rounded-lg border border-gray-200 bg-white px-3 py-2 text-xs font-medium text-gray-600 hover:bg-gray-50 focus-visible:outline-cyan-600"
          >
            {wide ? "Restore" : "Expand"}
          </button>
          <button
            type="button"
            aria-label={service ? "Close service configuration" : "Close component drawer"}
            onClick={onClose}
            className="rounded-lg border border-gray-200 bg-white px-3 py-2 text-xs font-medium text-gray-600 hover:bg-gray-50 focus-visible:outline-cyan-600"
          >
            Close
          </button>
        </div>
      </header>
      <div className="inspector-content min-h-0 flex-1 overflow-auto p-6">{children}</div>
    </aside>
  );
}
