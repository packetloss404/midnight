import { afterEach, describe, expect, it } from "vitest";
import {
  forgetOperationGroup,
  recalledOperationGroup,
  rememberOperationGroup,
} from "./operationGroupMemory";

afterEach(() => window.sessionStorage.clear());

describe("operationGroupMemory", () => {
  it("remembers one group per environment for the tab", () => {
    rememberOperationGroup("env-a", "group-1");
    rememberOperationGroup("env-b", "group-2");
    rememberOperationGroup("env-a", "group-3");
    expect(recalledOperationGroup("env-a")).toBe("group-3");
    expect(recalledOperationGroup("env-b")).toBe("group-2");
    expect(recalledOperationGroup(undefined)).toBeUndefined();
  });

  it("forgets only the group it was asked to forget", () => {
    rememberOperationGroup("env-a", "group-new");
    forgetOperationGroup("env-a", "group-old");
    expect(recalledOperationGroup("env-a")).toBe("group-new");
    forgetOperationGroup("env-a", "group-new");
    expect(recalledOperationGroup("env-a")).toBeUndefined();
  });

  it("ignores ids that could not have come from the API", () => {
    rememberOperationGroup("env-a", "has space");
    rememberOperationGroup("env-a", "x".repeat(129));
    expect(recalledOperationGroup("env-a")).toBeUndefined();
    window.sessionStorage.setItem("midnight.operation-group.env-a", "bad\nvalue");
    expect(recalledOperationGroup("env-a")).toBeUndefined();
  });
});
