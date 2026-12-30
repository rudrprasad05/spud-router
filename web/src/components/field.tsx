import { Switch } from "@/components/ui/switch";
import { useId, useState } from "react";
import { Input, Label } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

export function TextField({
  label,
  hint,
  error,
  value,
  onChange,
  mono,
  ...p
}: Omit<React.ComponentProps<"input">, "onChange" | "value"> & {
  label: string;
  hint?: React.ReactNode;
  error?: string;
  value: string;
  onChange: (v: string) => void;
  mono?: boolean;
}) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={!!error}
        aria-describedby={hint || error ? `${id}-h` : undefined}
        className={mono ? "figures" : undefined}
        {...p}
      />
      {error || hint ? (
        <p
          id={`${id}-h`}
          className={
            error ? "text-xs text-destructive" : "text-xs text-muted-foreground"
          }
        >
          {error || hint}
        </p>
      ) : null}
    </div>
  );
}

export function SelectField({
  label,
  hint,
  value,
  onChange,
  options,
}: {
  label: string;
  hint?: React.ReactNode;
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string }[];
}) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger id={id}>
          <SelectValue placeholder="Choose…" />
        </SelectTrigger>
        <SelectContent>
          {options.map((o) => (
            <SelectItem key={o.value} value={o.value}>
              {o.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {hint ? <p className="text-xs text-muted-foreground">{hint}</p> : null}
    </div>
  );
}

/** A speed in Mbit/s for people, kbit/s for the router. Empty is no limit. */
export function SpeedField({
  label,
  hint,
  kbit,
  onChange,
  empty = "No limit",
}: {
  label: string;
  empty?: string;
  hint?: React.ReactNode;
  kbit: number;
  onChange: (kbit: number) => void;
}) {
  const [text, setText] = useState<string | null>(null);
  const shown = text ?? (kbit ? String(kbit / 1000) : "");
  const bad = shown !== "" && !/^\d+([.,]\d{0,3})?$/.test(shown);
  return (
    <TextField
      label={label}
      mono
      inputMode="decimal"
      placeholder={empty}
      value={shown}
      hint={hint}
      error={bad ? "Enter a number, such as 25 or 1.5." : undefined}
      onChange={(v) => {
        setText(v);
        if (v === "" || /^\d+([.,]\d{0,3})?$/.test(v))
          onChange(Math.round(Number(v.replace(",", ".")) * 1000));
      }}
      onBlur={() => !bad && setText(null)}
    />
  );
}

export function SwitchField({
  label,
  hint,
  checked,
  onChange,
}: {
  label: string;
  hint?: string;
  checked: boolean;
  onChange: (on: boolean) => void;
}) {
  return (
    <label className="flex items-start gap-3 text-[13px]">
      <Switch checked={checked} onCheckedChange={onChange} aria-label={label} />
      <span>
        <span className="font-medium">{label}</span>
        {hint ? (
          <span className="block text-xs text-muted-foreground">{hint}</span>
        ) : null}
      </span>
    </label>
  );
}
