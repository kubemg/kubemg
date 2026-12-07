/** The least a popover keeps from the viewport's edge. */
const EDGE = 8

/**
 * Where a popover placed under its trigger starts: at the trigger's left edge,
 * moved left as far as it takes to stay on screen. On a narrow screen a filter
 * bar wraps and a trigger can end up near the right edge, where a panel at its
 * `left` would run off the viewport. Narrower than the panel, it is pinned to
 * the left edge.
 */
export function panelLeft(triggerLeft: number, panelWidth: number, viewportWidth: number): number {
  return Math.max(EDGE, Math.min(triggerLeft, viewportWidth - panelWidth - EDGE))
}
