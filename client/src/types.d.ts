// The types that weft check and weft lsp give to TypeScript.

declare module "@weftwood/runtime" {
  export interface Signal<T> {
    /** The current value. Read it with a call, such as count(). */
    (): T;
    set(value: T): void;
    /** Set the value to what fn returns for the current one. */
    update(fn: (value: T) => T): void;
  }

  /** The element class of an HTML or SVG tag. */
  export type ElementOf<Tag extends string> = Tag extends keyof HTMLElementTagNameMap
    ? HTMLElementTagNameMap[Tag]
    : Tag extends keyof SVGElementTagNameMap ? SVGElementTagNameMap[Tag] : HTMLElement;

  export function signal<T>(value: T): Signal<T>;
  /** A value that follows the signals fn reads. */
  export function computed<T>(fn: () => T): () => T;
  /** Run fn now and again when a signal it read changes. Returns a stop function. */
  export function effect(fn: () => void): () => void;
  /** Run fn when the island is removed, or before the current effect runs again. */
  export function onCleanup(fn: () => void): void;
  export function root<T>(fn: (dispose: () => void) => T): T;
  /** Apply pending updates now instead of in a microtask. */
  export function flush(): void;
  export function island<Root extends Element, Props>(name: string, setup: (root: Root, props: Props) => void): void;
  /** Import the code of the named islands with load() once one of them activates. */
  export function lazy(load: () => Promise<unknown>, ...names: string[]): void;
  export function isActive(el: Element): boolean;
  export function activate(el: Element): void;
  export function deactivate(el: Element): void;
  export function activateTree(root?: ParentNode): void;
  export function start(root?: Document | Element): void;
}

// What generated code calls.
declare module "@weftwood/runtime/dom" {
  import type { ElementOf } from "@weftwood/runtime";
  type Range = readonly [Comment, Comment];
  type Clone = (doc: Document) => Node;
  interface Sites {
    element<Tag extends string>(id: number): ElementOf<Tag>;
    range(id: string): Range;
  }
  type EventOf<Name extends string> = Name extends keyof HTMLElementEventMap ? HTMLElementEventMap[Name] : CustomEvent<any>;

  export function wireString(value: string): string;
  export function wireBool(value: boolean): boolean;
  export function safeInteger(value: number): number;
  export function wireFloat(value: number): number;
  export function integerOp(op: string, a: number, b: number): number;
  export function floatOp(op: string, a: number, b: number): number;
  export function byteLength(value: string): number;
  export function compareString(a: string, b: string): number;
  export function at<T>(items: readonly T[], index: number): T;
  export function slice<T>(items: readonly T[], low: number, high?: number): readonly T[];
  export function round(x: number): number;
  export function toLower(s: string): string;
  export function trimSpace(s: string): string;
  export function runeCount(s: string): number;
  export function sortBy<T>(items: readonly T[], enabled: boolean, key: (item: T) => string, order: readonly string[]): readonly T[];
  export function template(html: string): Clone;
  export function sites(root: Node, end?: Node | null): Sites;
  export function text(range: Range, read: () => unknown): void;
  export function attribute(el: Element, name: string, read: () => unknown, mode: string): void;
  export function number(el: HTMLInputElement, read: () => unknown): void;
  export function textarea(el: HTMLTextAreaElement, read: () => unknown): void;
  export function select(el: HTMLSelectElement, read: () => unknown): void;
  export function listen<El extends Element, Name extends string>(
    el: El, name: Name, handler: (event: EventOf<Name> & { readonly currentTarget: El }) => unknown,
  ): void;
  export function adoptBranch(range: Range, attach: ((sites: Sites) => void)[]): void;
  export function branch(range: Range, read: () => boolean, alternatives: [Clone, (sites: Sites) => void][]): void;
  export function rows<T>(
    parent: Element, read: () => readonly T[], key: (item: T) => string | number, clone: Clone,
    attach: (sites: Sites, item: () => T) => void,
  ): void;
  export const groups: typeof rows;
}

declare module "@weftwood/runtime/shader" {
  export function shader(canvas: Element, source: string, uniforms: [string, number, () => unknown][], file: string, baseLine: number): void;
}

declare module "@weftwood/runtime/server" {
  /** signal stops waiting for the answer, and cancels the request's context in Go. */
  export interface CallOptions { signal?: AbortSignal }
  export function call<T>(id: string, args: readonly unknown[], options?: CallOptions): Promise<T>;
}

// Files that scripts can import.
declare module "*.css" {}
declare module "*?worker&url" { const url: string; export default url; }
declare module "*.avif" { const url: string; export default url; }
declare module "*.gif" { const url: string; export default url; }
declare module "*.ico" { const url: string; export default url; }
declare module "*.jpeg" { const url: string; export default url; }
declare module "*.jpg" { const url: string; export default url; }
declare module "*.png" { const url: string; export default url; }
declare module "*.svg" { const url: string; export default url; }
declare module "*.webp" { const url: string; export default url; }
declare module "*.eot" { const url: string; export default url; }
declare module "*.otf" { const url: string; export default url; }
declare module "*.ttf" { const url: string; export default url; }
declare module "*.woff" { const url: string; export default url; }
declare module "*.woff2" { const url: string; export default url; }
declare module "*.mp3" { const url: string; export default url; }
declare module "*.mp4" { const url: string; export default url; }
declare module "*.ogg" { const url: string; export default url; }
declare module "*.wav" { const url: string; export default url; }
declare module "*.webm" { const url: string; export default url; }
declare module "*.glb" { const url: string; export default url; }
declare module "*.wasm" { const url: string; export default url; }
