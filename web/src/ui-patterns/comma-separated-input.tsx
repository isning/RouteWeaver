import { useEffect, useState, type ComponentProps } from "react";
import { Input } from "@/components/ui/input";

function arraysEqual(a: readonly string[], b: readonly string[]) {
  return a.length === b.length && a.every((item, index) => item === b[index]);
}

const defaultParse = (raw: string) =>
  raw.split(",").map((item) => item.trim()).filter(Boolean);

const defaultFormat = (values: readonly string[]) => values.join(", ");

export function CommaSeparatedInput({
  value,
  onValuesChange,
  parse = defaultParse,
  format = defaultFormat,
  onBlur,
  ...props
}: Omit<ComponentProps<typeof Input>, "value" | "onChange"> & {
  value: readonly string[];
  onValuesChange: (values: string[]) => void;
  parse?: (raw: string) => string[];
  format?: (values: readonly string[]) => string;
}) {
  const [draft, setDraft] = useState(() => format(value));
  const externalKey = JSON.stringify(value);

  useEffect(() => {
    setDraft((current) =>
      arraysEqual(parse(current), value) ? current : format(value),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [externalKey]);

  return (
    <Input
      {...props}
      value={draft}
      onChange={(event) => {
        const raw = event.target.value;
        setDraft(raw);
        onValuesChange(parse(raw));
      }}
      onBlur={(event) => {
        const parsed = parse(event.target.value);
        setDraft(format(parsed));
        onBlur?.(event);
      }}
    />
  );
}
