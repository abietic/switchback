import { ChevronRight } from "lucide-react";
import { Outlet, useMatches } from "react-router";
import { isSwitchbackRouteHandle, type SwitchbackRouteHandle } from "../../app/routeHandles";
import { ThemeControls } from "../../providers/ThemeProvider";
import { MobileNavigation } from "./MobileNavigation";
import { ProductNavigation } from "./ProductNavigation";

function currentHandle(matches: ReturnType<typeof useMatches>): SwitchbackRouteHandle {
  const handle = [...matches].reverse().find((match) => isSwitchbackRouteHandle(match.handle))?.handle;
  if (!isSwitchbackRouteHandle(handle)) {
    throw new Error("ProductShell requires a Switchback route handle");
  }
  return handle;
}

export function ProductShell() {
  const handle = currentHandle(useMatches());
  const navigationMode = handle.shellMode === "focused" ? "rail" : "expanded";

  return (
    <div className="product-shell" data-shell-mode={handle.shellMode} data-testid="product-shell">
      <aside className="product-sidebar">
        <div className="product-brand">
          <span aria-hidden="true" className="product-brand-mark">
            <svg viewBox="0 0 32 32" width="30" height="30" fill="none">
              <path d="M2 13 10 2h20l-6 8H13l-3 4 12 4-4 5L2 17z" fill="var(--nav-glow)" />
              <path d="m30 19-8 11H2l6-8h11l3-4-12-4 4-5 16 6z" fill="currentColor" />
            </svg>
          </span>
          {handle.shellMode === "overview" ? <strong>Switchback</strong> : null}
        </div>
        <ProductNavigation mode={navigationMode} />
      </aside>

      <div className="product-frame">
        <header className="product-header">
          <MobileNavigation />
          <div className="page-path">
            <span>Switchback</span>
            <ChevronRight size={14} aria-hidden="true" />
            <h1>{handle.title}</h1>
          </div>
          <ThemeControls />
        </header>
        <div className="product-canvas">
          <Outlet />
        </div>
      </div>
    </div>
  );
}
