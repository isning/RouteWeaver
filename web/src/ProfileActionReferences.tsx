import type { ActionRef } from "./types";
import { actionValue } from "./model";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";

export type ActionOption = {
  value: string;
  label: string;
  detail?: string;
  disabled?: boolean;
  entryID?: string;
  referenceID?: string;
  "aria-label"?: string;
};
export function filterActionOption(input: string, option?: ActionOption) {
  return `${option?.label || ""} ${option?.detail || ""} ${option?.entryID || ""} ${option?.referenceID || ""}`
    .toLowerCase()
    .includes(input.toLowerCase());
}
export function renderActionOption({ data }: { data: ActionOption }) {
  return data.referenceID || data.detail ? (
    <>
      {data.label}
      {data.detail && (
        <div className="profile-choice-detail text-xs text-muted-foreground">
          {data.detail}
        </div>
      )}
      {data.referenceID && (
        <div>
          <code>{data.referenceID}</code>
        </div>
      )}
    </>
  ) : (
    data.label
  );
}
export function ActionReferenceDetails({
  controlID,
  location,
  references,
  actions,
}: {
  controlID: string;
  location: string;
  references: ActionRef[];
  actions: ActionOption[];
}) {
  const options = actions.filter(
    (option) =>
      option.referenceID &&
      references.some((reference) => actionValue(reference) === option.value),
  );
  if (!options.length) return null;
  return (
    <details
      id={`${controlID}-references`}
      className="profile-linked-details profile-reference-details min-w-0 text-sm wrap-anywhere [&>summary]:cursor-pointer [&>p]:mt-2 [&>ul]:mt-2"
      aria-label={`${location}的引用详情`}
    >
      <summary className="min-h-11 sm:min-h-9 py-3">引用详情</summary>
      <ul>
        {options.map((option) => (
          <li key={option.value}>
            <Metadata><MetadataItem>{option.label}</MetadataItem><code>{option.referenceID}</code></Metadata>
          </li>
        ))}
      </ul>
    </details>
  );
}

