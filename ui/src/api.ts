// Small client for the We Up server. Milestone 2 adds the /api/v1 calls.

/** Returns true when the server and its database answer /healthz. */
export async function getHealth(signal?: AbortSignal): Promise<boolean> {
  try {
    const res = await fetch('/healthz', { signal, cache: 'no-store' })
    return res.ok
  } catch {
    return false
  }
}
