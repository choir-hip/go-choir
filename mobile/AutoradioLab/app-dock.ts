// The App Dock's paint, in shared code (app-dock.contract): each open page keeps one Rothko field, keyed by what it is.
// The address picks the colour family and the title moves the irregularity, so a page looks the same wherever it is docked.
// The paint is passed through whole: this file and app-dock.contract name none of its fields (rothko-field.ts owns them).
import { fieldPaint, type FieldPaint, type FieldTheme } from './rothko-field.ts';

export type DockPaint = { address: string; paint: FieldPaint };

/** The paint of one dock button, with its address so the dock finds it whatever order the answers land in. */
export function dockPaintFor(address: string, title: string, theme: FieldTheme): DockPaint {
  return { address, paint: fieldPaint(address, title, theme) };
}
