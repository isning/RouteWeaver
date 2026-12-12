import { useCallback, useEffect, useRef, useState, type ComponentProps, type Key } from "react";
import { Input } from "@/components/ui/input";

function decimalPlaces(n: number): number {
  if (!Number.isFinite(n)) return 0;
  const [mantissa, expPart] = String(n).toLowerCase().split("e");
  const frac = mantissa.split(".")[1]?.length ?? 0;
  const exp = expPart ? Number(expPart) : 0;
  return Math.max(0, frac - exp);
}

type Props = Omit<ComponentProps<typeof Input>, "value" | "defaultValue" | "onChange" | "onInput" | "type" | "min" | "max" | "step"> & {
  value?: number | null;
  /** Initial spelling for a caller that retains raw input across task remounts. */
  initialInputText?: string;
  onValueChange?: (value: number | null) => void;
  onInputText?: (text: string) => void;
  resetKey?: Key;
  min?: number;
  max?: number;
  step?: number;
  precision?: number;
};

/** Preserve incomplete numeric edits locally; never round or commit on blur. */
export function NumericInput({ resetKey, ...props }: Props) {
  return <NumericControl key={resetKey} {...props} />;
}
function NumericControl({ value, initialInputText, onValueChange, onInputText, min, max, step = 1, precision, onKeyDown, ref, ...props }: Props) {
  const [text, setText] = useState(initialInputText ?? (value == null ? "" : String(value)));
  const emitted = useRef<number | null | undefined>(initialInputText === undefined ? undefined : value);
  const control = useRef<HTMLInputElement | null>(null);
  const setControlRef = useCallback((node: HTMLInputElement | null) => {
    control.current = node;
    if (typeof ref === "function") return ref(node);
    if (ref) ref.current = node;
  }, [ref]);
  useEffect(() => {
    if (value !== emitted.current) {
      // An external value is now the synchronized baseline too. Returning to
      // an older number must not be mistaken for the initial raw spelling.
      emitted.current = value;
      setText(value == null ? "" : String(value));
    }
  }, [value]);
  const numeric = text.trim() !== "" && /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(text) ? Number(text) : undefined;
  const invalid = text !== "" && (numeric === undefined || !Number.isFinite(numeric) || min !== undefined && numeric < min || max !== undefined && numeric > max || precision === 0 && !Number.isInteger(numeric));
  useEffect(() => { control.current?.setCustomValidity(invalid ? "请输入范围内的有效数值" : ""); }, [invalid]);
  const change = (raw: string) => {
    setText(raw);
    if (raw === "") { emitted.current = null; onValueChange?.(null); }
    else if (/^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(raw) && Number.isFinite(Number(raw))) {
      emitted.current = Number(raw);
      onValueChange?.(Number(raw));
    }
    onInputText?.(raw);
  };
  return <Input {...props} ref={setControlRef} type="text" role="spinbutton" inputMode={precision === 0 ? "numeric" : "decimal"} value={text}
    aria-valuenow={Number.isFinite(numeric) ? numeric : undefined} aria-valuemin={min} aria-valuemax={max} aria-invalid={props["aria-invalid"] || invalid || undefined}
    onChange={event => change(event.target.value)} onKeyDown={event => {
      onKeyDown?.(event);
      if (props.readOnly || props.disabled || event.defaultPrevented || event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
      event.preventDefault();
      let next = (numeric ?? 0) + (event.key === "ArrowUp" ? step : -step);
      const places = precision ?? Math.max(decimalPlaces(step), numeric !== undefined ? decimalPlaces(numeric) : 0);
      next = Number(next.toFixed(Math.min(20, Math.max(0, places)))) || 0;
      if (min !== undefined) next = Math.max(min, next);
      if (max !== undefined) next = Math.min(max, next);
      change(String(next));
    }} />;
}
