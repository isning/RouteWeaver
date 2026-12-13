// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { ConfirmationProvider } from "@/ui-patterns/confirmations";
import {
  ProfileRulePipeline,
  evaluateMatchExpression,
  parseQuickRuleInput,
  type DraftRule,
} from "./ProfileRulePipeline";
import type { ActionRef, RuleResource } from "./types";

afterEach(cleanup);

const sampleResources: RuleResource[] = [
  {
    id: "res-openai",
    name: "OpenAI Rules",
    updatePolicy: "follow",
    formats: [{
      location: "remote",
      format: "mrs",
      behavior: "domain",
      revision: "v1",
      digest: "",
    }],
  },
];

function actionValue(action: ActionRef): string {
  return action.ref ? `${action.kind}:${action.ref}` : action.kind;
}

function parseAction(value: string): ActionRef {
  const [kind, ...rest] = value.split(":");
  const ref = rest.join(":");
  return ref ? { kind: kind as ActionRef["kind"], ref } : { kind: kind as ActionRef["kind"] };
}

function actionDisplayLabel(action: ActionRef): string {
  if (action.kind === "direct") return "直连";
  if (action.kind === "reject") return "拒绝";
  if (action.kind === "group" && action.ref === "grp-ai") return "AI 专线";
  if (action.kind === "group" && action.ref === "grp-proxy") return "主代理";
  return action.ref || action.kind;
}

let seq = 100;

function Harness({ initialRules }: { initialRules: DraftRule[] }) {
  const [rules, setRules] = useState<DraftRule[]>(initialRules);
  return (
    <ConfirmationProvider>
      <ProfileRulePipeline
        rules={rules}
        defaultAction={{ kind: "group", ref: "grp-proxy" }}
        defaultActionLabel="主代理"
        resources={sampleResources}
        profileResources={sampleResources}
        targetAdapterID="mihomo"
        tunEnabled={false}
        sniffEnabled={true}
        ruleActionOptions={[
          { value: "direct", label: "直连" },
          { value: "reject", label: "拒绝" },
          { value: "group:grp-proxy", label: "主代理" },
          { value: "group:grp-ai", label: "AI 专线" },
        ]}
        actionValue={actionValue}
        parseAction={parseAction}
        actionDisplayLabel={actionDisplayLabel}
        actionControlID={({ id }) => `rule-action-${id}`}
        destinationErrors={new Set()}
        retainedActionValues={new Set()}
        newID={(prefix) => `${prefix}-${++seq}`}
        onUpdateRules={(next) => setRules(next)}
        onSelectRuleAction={(index, action) =>
          setRules((prev) => prev.map((r, i) => (i === index ? { ...r, action } : r)))
        }
        onOpenGroupTask={vi.fn()}
        renderActionDetails={() => null}
      />
    </ConfirmationProvider>
  );
}

describe("parseQuickRuleInput", () => {
  it("detects Clash CSV syntax, wildcard suffixes, IPs, CIDRs, and plain domains", () => {
    expect(parseQuickRuleInput("DOMAIN-SUFFIX,openai.com,Proxy")?.match).toEqual({
      op: "domain-suffix",
      value: "openai.com",
    });
    expect(parseQuickRuleInput("DOMAIN,api.github.com")?.match).toEqual({
      op: "domain",
      value: "api.github.com",
    });
    expect(parseQuickRuleInput("IP-CIDR,192.168.0.0/16,DIRECT")?.match).toEqual({
      op: "ip-cidr",
      value: "192.168.0.0/16",
    });
    expect(parseQuickRuleInput("*.claude.ai")?.match).toEqual({
      op: "domain-suffix",
      value: "claude.ai",
    });
    expect(parseQuickRuleInput("10.0.0.1")?.match).toEqual({
      op: "ip-cidr",
      value: "10.0.0.1/32",
    });
    expect(parseQuickRuleInput("# comment")).toBeNull();
  });
});

describe("evaluateMatchExpression", () => {
  it("matches domains, IPv4 CIDRs, ruleset hints, and AND/OR/NOT compositions", () => {
    expect(
      evaluateMatchExpression({ op: "domain-suffix", value: "openai.com" }, "api.openai.com", []),
    ).toBe(true);
    expect(
      evaluateMatchExpression({ op: "ip-cidr", value: "192.168.0.0/16" }, "192.168.12.34", []),
    ).toBe(true);
    expect(
      evaluateMatchExpression({ op: "ip-cidr", value: "192.168.0.0/16" }, "10.0.0.1", []),
    ).toBe(false);
    expect(
      evaluateMatchExpression(
        {
          op: "and",
          children: [
            { op: "domain-suffix", value: "example.com" },
            { op: "not", children: [{ op: "domain", value: "blocked.example.com" }] },
          ],
        },
        "ok.example.com",
        [],
      ),
    ).toBe(true);
    expect(
      evaluateMatchExpression({ op: "resource", value: "res-openai" }, "chatgpt.com", sampleResources),
    ).toBe(true);
  });
});

describe("ProfileRulePipeline", () => {
  it("supports quick-add, batch paste with deduplication, and 1-click preset packs", async () => {
    const user = userEvent.setup();
    render(<Harness initialRules={[]} />);

    // Quick-add
    const quickInput = screen.getByLabelText("快速添加规则");
    await user.type(quickInput, "*.openai.com{Enter}");
    expect(screen.getByText("*.openai.com")).toBeTruthy();

    // Batch paste (includes duplicate openai.com + new rule + comment)
    await user.click(screen.getByRole("button", { name: /批量粘贴/ }));
    const batchBox = screen.getByLabelText("批量粘贴分流规则");
    await user.type(batchBox, "# comment\nDOMAIN-SUFFIX,openai.com\nIP-CIDR,100.64.0.0/10\n");
    await user.click(screen.getByRole("button", { name: "批量添加" }));
    expect(screen.getByText("100.64.0.0/10")).toBeTruthy();

    // 1-click preset pack
    await user.click(screen.getByRole("button", { name: /常用场景/ }));
    await user.click(screen.getByRole("button", { name: "+ 局域网直连" }));
    expect(screen.getByText("192.168.0.0/16")).toBeTruthy();
    expect(screen.getByText("10.0.0.0/8")).toBeTruthy();
  });

  it("simulates rule hits and filters by destination category", async () => {
    const user = userEvent.setup();
    const initialRules: DraftRule[] = [
      { id: "r1", match: { op: "ip-cidr", value: "192.168.0.0/16" }, action: { kind: "direct" } },
      { id: "r2", match: { op: "domain-suffix", value: "openai.com" }, action: { kind: "group", ref: "grp-ai" } },
      { id: "r3", match: { op: "domain-suffix", value: "ads.example" }, action: { kind: "reject" } },
      { id: "r4", match: { op: "domain", value: "github.com" }, action: { kind: "group", ref: "grp-proxy" } },
      { id: "r5", match: { op: "domain-suffix", value: "claude.ai" }, action: { kind: "group", ref: "grp-ai" } },
    ];
    render(<Harness initialRules={initialRules} />);

    // With 5+ rules, rows start compact (collapsed) and expand on click
    expect(screen.queryByRole("textbox", { name: "规则匹配值" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "编辑规则 2" }));
    expect(screen.getByRole("textbox", { name: "规则匹配值" })).toBeTruthy();

    // Simulator hit
    const sim = screen.getByLabelText("实时命中测试");
    await user.type(sim, "api.openai.com");
    expect(screen.getByText(/第 2 条/)).toBeTruthy();

    // Simulator fallback
    await user.clear(sim);
    await user.type(sim, "unknown.example.org");
    expect(screen.getByRole("status").textContent).toContain("主代理");

    // Destination filter pill
    await user.clear(sim);
    const filterGroup = screen.getByRole("group", { name: "按去向筛选规则" });
    await user.click(within(filterGroup).getByRole("button", { name: /直连/ }));
    expect(screen.getByText("192.168.0.0/16")).toBeTruthy();
    expect(screen.queryByText("*.openai.com")).toBeNull();
  });
});
