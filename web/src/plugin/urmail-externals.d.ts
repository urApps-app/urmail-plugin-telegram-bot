declare module "@urmail/sdk" {
  import type { ReactNode } from "react";

  export interface ExtensionApiClient {
    request<T = unknown>(path: string, init?: RequestInit): Promise<T>;
    get<T = unknown>(path: string): Promise<T>;
    post<T = unknown>(path: string, body?: unknown): Promise<T>;
  }

  export interface ExtensionRouter {
    navigate(to: string): void;
    getCurrentPath(): string;
  }

  export interface ExtensionI18n {
    textdomain: string;
    load(locale: string): Promise<Record<string, string>>;
    t(
      key: string,
      paramsOrDefault?: Record<string, unknown> | string,
      maybeParams?: Record<string, unknown>,
    ): string;
  }

  export interface RegionItem<TContext = Record<string, unknown>> {
    id: string;
    namespace?: string;
    priority?: number;
    when?: (context: TContext) => boolean;
    render: (context: TContext) => ReactNode;
    fallbackRegions?: string[];
  }

  export interface ScopedRegions {
    register<TContext = Record<string, unknown>>(
      regionName: string,
      item: RegionItem<TContext>,
    ): () => void;
    removeAll(): number;
  }

  export interface ScopedHooks {
    addFilter<T = unknown>(
      hookName: string,
      callback: (value: T, ...args: unknown[]) => T,
      priority?: number,
    ): () => void;
    removeFilter(hookName: string): number;
    applyFilters<T>(hookName: string, initialValue: T, ...args: unknown[]): T;
    addAction(
      hookName: string,
      callback: (...args: unknown[]) => void,
      priority?: number,
    ): () => void;
    removeAction(hookName: string): number;
    doAction(hookName: string, ...args: unknown[]): void;
    removeAll(): number;
  }

  export interface UrMailPluginContext {
    pluginId: string;
    namespace: `plugin:${string}`;
    hooks: ScopedHooks;
    regions: ScopedRegions;
    i18n: ExtensionI18n;
    api: ExtensionApiClient;
    router: ExtensionRouter;
  }
}

declare module "@urmail/i18n" {
  export interface UseExtensionTranslationResult {
    t: (
      key: string,
      paramsOrDefault?: Record<string, unknown> | string,
      maybeParams?: Record<string, unknown>,
    ) => string;
    locale: string;
    ready: boolean;
    textdomain: string;
  }

  export function useExtensionTranslation(
    textdomain: string,
    localeOverride?: string,
  ): UseExtensionTranslationResult;

  export function loadTextdomain(
    domain: string,
    locale: string,
  ): Promise<Record<string, string>>;
}

declare module "@urmail/ui" {
  import type {
    ButtonHTMLAttributes,
    HTMLAttributes,
    ReactNode,
  } from "react";

  export function Badge(
    props: HTMLAttributes<HTMLSpanElement> & {
      variant?: "default" | "secondary" | "destructive" | "outline";
    },
  ): ReactNode;

  export function Button(
    props: ButtonHTMLAttributes<HTMLButtonElement> & {
      variant?: "default" | "destructive" | "outline" | "secondary" | "ghost" | "link";
      size?: "default" | "sm" | "lg" | "icon";
    },
  ): ReactNode;

  export function Card(props: HTMLAttributes<HTMLDivElement>): ReactNode;
  export function CardHeader(props: HTMLAttributes<HTMLDivElement>): ReactNode;
  export function CardTitle(props: HTMLAttributes<HTMLDivElement>): ReactNode;
  export function CardDescription(props: HTMLAttributes<HTMLDivElement>): ReactNode;
  export function CardContent(props: HTMLAttributes<HTMLDivElement>): ReactNode;
  export function CardFooter(props: HTMLAttributes<HTMLDivElement>): ReactNode;

  export function Switch(props: {
    id?: string;
    checked?: boolean;
    onCheckedChange?: (checked: boolean) => void;
    disabled?: boolean;
    className?: string;
    "aria-label"?: string;
  }): ReactNode;
}
