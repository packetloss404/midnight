// Remembers the last Apply & Deploy operation group per environment for the
// current tab, so a reload (or switching environments and back) still shows
// that rollout's progress. Only the opaque group id is stored; the group's
// state is always re-read from the server, which re-checks access. Tab-scoped
// sessionStorage is deliberate: a group is not something to resurface in a
// new window or another user's session.

const PREFIX = "midnight.operation-group.";
const MAX_ID_LENGTH = 128;

function storage(): Storage | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.sessionStorage;
  } catch {
    // Storage can be unavailable (privacy modes, sandboxed frames).
    return undefined;
  }
}

function validId(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    value.length <= MAX_ID_LENGTH &&
    /^[\x21-\x7e]+$/.test(value)
  );
}

export function rememberOperationGroup(environmentId: string, groupId: string) {
  if (!validId(environmentId) || !validId(groupId)) return;
  try {
    storage()?.setItem(PREFIX + environmentId, groupId);
  } catch {
    // Quota or access errors only cost the reload convenience.
  }
}

export function recalledOperationGroup(environmentId?: string): string | undefined {
  if (!validId(environmentId)) return undefined;
  const value = storage()?.getItem(PREFIX + environmentId);
  return validId(value) ? value : undefined;
}

// Forgets the environment's group, or only groupId when given, so a stale
// read cannot clear a newer group recorded by another action.
export function forgetOperationGroup(environmentId: string, groupId?: string) {
  if (!validId(environmentId)) return;
  const store = storage();
  if (!store) return;
  if (groupId === undefined || store.getItem(PREFIX + environmentId) === groupId) {
    store.removeItem(PREFIX + environmentId);
  }
}
