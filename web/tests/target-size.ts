import type { Page } from "@playwright/test";

/**
 * Touch layouts (< 640px) keep 44px targets. Desktop uses the console's compact
 * rhythm: 36px standard controls and 32px explicitly compact actions.
 */
export const touchTargetMinimum = (page: Page) =>
  (page.viewportSize()?.width ?? 1280) < 640 ? 44 : 32;
