import type { ComponentType, ReactNode } from "react";

interface PanelPage<Page extends string> {
  id: Page;
  label: string;
  icon: ComponentType<{ size?: number; className?: string }>;
}

export function PanelNavigation<Page extends string>({
  label,
  pages,
  selected,
  onSelect,
  sidebar,
  compactSidebar,
  className,
  children,
}: {
  label: string;
  pages: readonly PanelPage<Page>[];
  selected: Page | null;
  onSelect: (page: Page) => void;
  sidebar?: ReactNode;
  compactSidebar?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  const buttons = (compact: boolean) =>
    pages.map(({ id, label: title, icon: Icon }) => (
      <button
        key={id}
        type="button"
        aria-current={selected === id ? "page" : undefined}
        onClick={() => onSelect(id)}
        className={`cursor-pointer rounded-md ${
          compact ? "px-2.5 py-1 text-[12px]" : "flex items-center gap-2 px-2 py-1.5 text-left text-[12.5px]"
        } ${selected === id ? "bg-hover text-bright" : "text-muted hover:bg-hover hover:text-bright"}`}
      >
        {!compact && <Icon size={13} className="shrink-0 text-muted" />}
        {title}
      </button>
    ));

  return (
    <div className={`@container flex min-h-0 min-w-0 flex-1 bg-canvas ${className ?? ""}`}>
      <aside className="hidden w-56 shrink-0 flex-col gap-3 border-r border-line/50 px-3 py-4 @[32rem]:flex">
        {sidebar}
        <nav aria-label={label} className="flex flex-col gap-0.5">
          {buttons(false)}
        </nav>
      </aside>
      <div className="min-h-0 min-w-0 flex-1 overflow-y-auto">
        <div className="panel-navigation-content mx-auto w-full max-w-2xl px-4 py-5 @[32rem]:px-8 @[32rem]:py-6">
          {compactSidebar && <div className="mb-3 @[32rem]:hidden">{compactSidebar}</div>}
          <nav aria-label={label} className="mb-4 flex flex-wrap gap-1 @[32rem]:hidden">
            {buttons(true)}
          </nav>
          {children}
        </div>
      </div>
    </div>
  );
}
