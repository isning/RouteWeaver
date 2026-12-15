import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { TabsTrigger } from "@/components/ui/tabs";

export const platformSettingsPageClass = "platform-settings-page mx-auto flex w-full min-w-0 max-w-[96rem] flex-col gap-6";

const platformSettingsTabs = [
  { key: "basic", label: "基础与外观" },
  { key: "subscription", label: "订阅与分发" },
  { key: "backup", label: "备份与维护" },
] as const;

/** The pending and ready bands use the same wrapping and touch-target geometry. */
export function PlatformSettingsTabList({
  disabled = false,
}: {
  disabled?: boolean;
}) {
  return (
    <div className="border-b">
      <ScrollableTabsList aria-label="平台设置分类" variant="line" className="gap-2.5 sm:gap-5 px-0">
        {platformSettingsTabs.map((tab) => (
          <TabsTrigger key={tab.key} value={tab.key} disabled={disabled}>
            {tab.label}
          </TabsTrigger>
        ))}
      </ScrollableTabsList>
    </div>
  );
}
