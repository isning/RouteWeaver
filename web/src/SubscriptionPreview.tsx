import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { CodePreview } from "./components";
import { redact } from "./model";
import type { Preview } from "./types";

// Delivery is derived from the checked candidate, never the cached Output or
// the mere presence of a remote rule-file reference.
export function previewUsesBundle(preview?: Preview | null) {
  return (
    preview?.valid === true &&
    typeof preview.previewDigest === "string" &&
    preview.previewDigest.length > 0 &&
    Array.isArray(preview.resources) &&
    preview.resources.some(
      (resource) =>
        resource?.location === "local" &&
        typeof resource.acceptedVersion === "string" &&
        resource.acceptedVersion.length > 0,
    )
  );
}

export function PublicationTechnicalPreview({
  artifacts,
  label = "技术配置（可选查看）",
}: {
  artifacts: Preview["artifacts"];
  label?: string;
}) {
  if (!artifacts?.length) return null;
  return (
    <Accordion type="multiple">
      <AccordionItem value="technical">
        <AccordionTrigger>{label}</AccordionTrigger>
        <AccordionContent forceMount className="data-[state=closed]:hidden">
          {artifacts.map((artifact) => (
            <div key={artifact.path}>
              <h4>{artifact.path}</h4>
              <CodePreview content={redact(artifact.content)} />
            </div>
          ))}
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  );
}
