// Whether this machine is slow, as the page's head script decided before the app began (app.json; the text is frontend/src/lib/slow-host.js).
// Read once: a page keeps its tier, so no field is drawn from two of them. Frames that come late during a visit count from the next page load on.
// A native host has no such script and is never slow here (open: an old Android phone with the native app).
let slow: boolean | undefined;
export function isSlowHost(again = false): boolean {
  if (slow === undefined || again) {
    try { slow = (globalThis as { choirWeb?: { slow?: () => boolean } }).choirWeb?.slow?.() === true; } catch { slow = false; }
  }
  return slow;
}
/** The tier of the fields (design system, C12): 1 on a slow machine, else 2. */
export const fieldTier = (): number => (isSlowHost() ? 1 : 2);
