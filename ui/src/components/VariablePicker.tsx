import { useEffect, useId, useRef, useState } from "react";
import { Braces, ChevronDown, Search } from "lucide-react";
import type { ConfigVariables } from "../lib/configVars";
import "./VariablePicker.css";

export function VariablePicker({
  variables,
  onInsert,
  context = {},
}: {
  variables: ConfigVariables;
  onInsert: (token: string) => void;
  context?: Record<string, string>;
}) {
  const id = useId();
  const panel = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const [group, setGroup] = useState(0);
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!open) return;
    const dismiss = (e: Event) => {
      if (
        e.target instanceof Node &&
        (panel.current?.contains(e.target) ||
          trigger.current?.contains(e.target))
      )
        return;
      panel.current?.hidePopover();
    };
    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("focusin", dismiss);
    document.addEventListener("scroll", dismiss, true);
    window.addEventListener("resize", dismiss);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("focusin", dismiss);
      document.removeEventListener("scroll", dismiss, true);
      window.removeEventListener("resize", dismiss);
    };
  }, [open]);
  const groups = [
    variables.platform.map((p) => ({
      name: p.label,
      token: p.token,
      detail: context[p.token] || p.group,
      hint: p.description,
    })),
    variables.vars.map((v) => ({
      name: v.name,
      token: v.token,
      detail: v.scope,
      hint: v.scope,
    })),
  ];
  const term = query.trim().toLowerCase();
  const items = term
    ? groups
        .flat()
        .filter((v) =>
          [v.name, v.token, v.detail, v.hint]
            .join(" ")
            .toLowerCase()
            .includes(term),
        )
    : (groups[group] ?? []);
  const active = items[index] ?? items[0];
  function choose(token: string) {
    panel.current?.hidePopover();
    onInsert(token);
  }
  function toggle() {
    const el = panel.current!;
    if (el.matches(":popover-open")) {
      el.hidePopover();
      return;
    }
    setGroup(variables.platform.length ? 0 : 1);
    setQuery("");
    setIndex(0);
    const rect = trigger.current!.getBoundingClientRect();
    const below = innerHeight - rect.bottom - 14;
    const above = below < 330 && rect.top > below;
    el.style.right =
      Math.max(8, Math.min(innerWidth - rect.right, innerWidth - 352)) + "px";
    el.style.top = above ? "auto" : rect.bottom + 6 + "px";
    el.style.bottom = above ? innerHeight - rect.top + 6 + "px" : "auto";
    el.style.maxHeight = (above ? rect.top - 14 : below) + "px";
    el.showPopover();
    el.querySelector("input")?.focus({ preventScroll: true });
  }
  return (
    <>
      <button
        type="button"
        ref={trigger}
        className="var-trigger"
        aria-expanded={open}
        aria-controls={id}
        onClick={toggle}
      >
        <Braces size={15} />
        Insert variable
        <ChevronDown size={14} />
      </button>
      <div
        popover="manual"
        id={id}
        ref={panel}
        className="var-popup"
        onToggle={(e) => setOpen(e.currentTarget.matches(":popover-open"))}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            panel.current?.hidePopover();
            trigger.current?.focus();
          }
        }}
      >
        <label>
          <Search size={16} />
          <input
            aria-label="Search variables"
            role="combobox"
            aria-expanded="true"
            aria-controls={id + "-list"}
            aria-activedescendant={
              active ? id + "-" + items.indexOf(active) : undefined
            }
            value={query}
            placeholder="Search variables…"
            onChange={(e) => {
              setQuery(e.target.value);
              setIndex(0);
            }}
            onKeyDown={(e) => {
              if (!active) return;
              if (e.key === "Enter") {
                e.preventDefault();
                choose(active.token);
              }
              if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                e.preventDefault();
                const next =
                  (items.indexOf(active) +
                    (e.key === "ArrowDown" ? 1 : -1) +
                    items.length) %
                  items.length;
                setIndex(next);
                document
                  .getElementById(id + "-" + next)
                  ?.scrollIntoView({ block: "nearest" });
              }
            }}
          />
          <kbd>Esc</kbd>
        </label>
        {!term && (
          <div className="var-groups">
            {["Platform", "Environment"].map((name, i) => (
              <button
                type="button"
                key={name}
                aria-pressed={i === group}
                onClick={() => {
                  setGroup(i);
                  setIndex(0);
                  panel.current?.querySelector("input")?.focus();
                }}
              >
                {name}
              </button>
            ))}
          </div>
        )}
        <div role="listbox" aria-label="Variables" id={id + "-list"}>
          {items.map((v, i) => (
            <button
              type="button"
              tabIndex={-1}
              role="option"
              id={id + "-" + i}
              aria-selected={active === v}
              key={v.token + i}
              title={v.hint}
              onMouseMove={() => setIndex(i)}
              onClick={() => choose(v.token)}
            >
              <span>{v.name}</span>
              <small>{v.detail}</small>
            </button>
          ))}
          {!items.length && (
            <p className="p-3 text-sm">No matching variables</p>
          )}
        </div>
        {active && (
          <div className="var-preview">
            <code>{active.token}</code>
            <span>↵ Insert</span>
          </div>
        )}
      </div>
    </>
  );
}
