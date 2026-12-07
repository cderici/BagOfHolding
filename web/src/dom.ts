// Helpers that build DOM nodes. Text goes into the page only as text nodes
// and attribute values, never parsed as HTML.

export type Child = Node | string | null | undefined | false;
type Prop = string | number | boolean | ((e: Event) => void) | undefined;

/** Returns the element with the id; index.html holds every id the script looks up. */
export function byId<T extends HTMLElement = HTMLElement>(id: string): T {
  const e = document.getElementById(id);
  if (!e) throw new Error(`the page has no #${id}`);
  return e as T;
}

/**
 * Creates an element. A prop "onX" with a function adds a listener for
 * event X; true sets an empty attribute; false and undefined set nothing;
 * "class" sets the class list; anything else sets the attribute.
 */
export function h<K extends keyof HTMLElementTagNameMap>(tag: K, props: Record<string, Prop> = {}, ...children: (Child | Child[])[]): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === false) continue;
    if (typeof v === "function") el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, "");
    else if (k === "class") el.className = String(v);
    else el.setAttribute(k, String(v));
  }
  for (const c of children.flat()) if (c !== null && c !== undefined && c !== false) el.append(c);
  return el;
}

const svgNS = "http://www.w3.org/2000/svg";

/** A 24 × 24 line icon drawn with the given paths in the current colour. */
export function icon(...paths: string[]): SVGSVGElement {
  const svg = document.createElementNS(svgNS, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.8");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");
  for (const d of paths) {
    const p = document.createElementNS(svgNS, "path");
    p.setAttribute("d", d);
    svg.append(p);
  }
  return svg;
}

export const searchIcon = () => icon("M10.5 4a6.5 6.5 0 1 0 0 13a6.5 6.5 0 1 0 0-13Z", "m20 20-4.8-4.8");
export const boxIcon = () => icon("M4 8.5 12 4.5l8 4v8L12 20.5l-8-4Z", "M4 8.5 12 12.5l8-4M12 12.5v8");
export const closeIcon = () => icon("M6 6l12 12M18 6 6 18");

/** Replaces an element's children, leaving out null, undefined and false. */
export function fill(el: Element, ...children: (Child | Child[])[]): void {
  el.replaceChildren(...children.flat().filter((c): c is Node | string => c !== null && c !== undefined && c !== false));
}
