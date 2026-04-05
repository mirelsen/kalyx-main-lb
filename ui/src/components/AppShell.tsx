import { useEffect, useState } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { apiGet } from "../lib/api";
import { clearSession, getAdminIconDataURL, getAdminLogoutTimeoutMinutes, getRole, getSession, setAdminIconDataURL, setAdminLogoutTimeoutMinutes } from "../lib/auth";
import { navItems } from "../lib/navigation";
import kalyxLogo from "../assets/kalyx-logo.png";

type AppShellProps = {
  children: React.ReactNode;
};

export default function AppShell({ children }: AppShellProps) {
  const role = getRole();
  const navigate = useNavigate();
  const location = useLocation();
  const visibleItems = navItems.filter((item) => item.roles.includes(role));
  const navLabel = (path: string, label: string) => {
    if (role === "RESELLER" && path === "/resellers") return "Subreseller";
    return label;
  };
  const session = getSession();
  const accountLabel = String(session?.username || "").trim() || role;
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [adminIcon, setAdminIcon] = useState(getAdminIconDataURL());
  const [creditBalance, setCreditBalance] = useState<number | null>(null);
  const isCreditRole = role === "RESELLER" || role === "SUBRESELLER";
  const creditLabel =
    creditBalance == null || !Number.isFinite(creditBalance) ? "Credits: -" : `Credits: ${creditBalance.toFixed(2)}`;

  useEffect(() => {
    setMobileMenuOpen(false);
  }, [location.pathname]);

  useEffect(() => {
    if (role !== "ADMIN") return;
    void (async () => {
      try {
        const resp = await apiGet<{ logout_timeout_minutes?: number; icon_data_url?: string }>("/api/admin/profile");
        const timeout = Number(resp.logout_timeout_minutes ?? 30);
        if (Number.isFinite(timeout)) {
          setAdminLogoutTimeoutMinutes(timeout);
        }
        const icon = String(resp.icon_data_url ?? "");
        setAdminIconDataURL(icon);
        setAdminIcon(icon);
      } catch {
        // keep local fallback
      }
    })();
  }, [role]);

  useEffect(() => {
    if (!isCreditRole) {
      setCreditBalance(null);
      return;
    }
    let cancelled = false;
    const loadCredits = async () => {
      try {
        const resp = await apiGet<{ balance: number }>("/api/admin/credits");
        if (cancelled) return;
        const next = Number(resp.balance ?? 0);
        setCreditBalance(Number.isFinite(next) ? next : 0);
      } catch {
        if (!cancelled) setCreditBalance((prev) => prev ?? 0);
      }
    };
    void loadCredits();
    const intervalId = window.setInterval(() => {
      void loadCredits();
    }, 10000);
    const onFocus = () => {
      void loadCredits();
    };
    window.addEventListener("focus", onFocus);
    return () => {
      cancelled = true;
      window.clearInterval(intervalId);
      window.removeEventListener("focus", onFocus);
    };
  }, [isCreditRole, location.pathname]);

  useEffect(() => {
    const timeoutMs = getAdminLogoutTimeoutMinutes() * 60_000;
    let timer: number | null = null;
    const touch = () => {
      if (timer !== null) {
        window.clearTimeout(timer);
      }
      timer = window.setTimeout(() => {
        clearSession();
        navigate("/login");
      }, timeoutMs);
    };
    touch();
    const events: Array<keyof WindowEventMap> = ["mousemove", "mousedown", "keydown", "touchstart", "scroll"];
    events.forEach((evt) => window.addEventListener(evt, touch, { passive: true }));
    return () => {
      if (timer !== null) window.clearTimeout(timer);
      events.forEach((evt) => window.removeEventListener(evt, touch));
    };
  }, [navigate, location.pathname]);

  const onLogout = () => {
    clearSession();
    navigate("/login");
  };

  return (
    <div className="app-root">
      <header className="top-nav">
        <button
          className="mobile-menu-btn"
          type="button"
          aria-label="Toggle navigation menu"
          onClick={() => setMobileMenuOpen((prev) => !prev)}
        >
          <span />
          <span />
          <span />
        </button>
        <div className="brand">
          <img src={kalyxLogo} alt="Kalyx" className="brand-logo" />
        </div>
        <nav className="menu">
          {visibleItems.map((item) => (
            <NavLink
              key={item.path}
              to={item.path}
              className={({ isActive }) => (isActive ? "menu-link active" : "menu-link")}
            >
              {navLabel(item.path, item.label)}
            </NavLink>
          ))}
        </nav>
        <div className="nav-actions">
          {role === "ADMIN" && adminIcon ? <img src={adminIcon} alt="admin icon" style={{ width: 26, height: 26, borderRadius: 6, objectFit: "cover" }} /> : null}
          {isCreditRole ? <span className="role-badge">{creditLabel}</span> : null}
          {role === "ADMIN" ? <NavLink to="/admin/settings" className="role-badge">{accountLabel}</NavLink> : <span className="role-badge">{accountLabel}</span>}
          <button className="btn btn-secondary" onClick={onLogout}>
            Logout
          </button>
        </div>
      </header>
      {mobileMenuOpen ? <button className="mobile-overlay" type="button" aria-label="Close menu" onClick={() => setMobileMenuOpen(false)} /> : null}
      <aside className={`mobile-drawer ${mobileMenuOpen ? "open" : ""}`} aria-hidden={!mobileMenuOpen}>
        <div className="mobile-drawer-header">
          <div className="brand">
            <img src={kalyxLogo} alt="Kalyx" className="brand-logo brand-logo-mobile" />
          </div>
          <button className="btn btn-secondary btn-mini" type="button" onClick={() => setMobileMenuOpen(false)}>
            Close
          </button>
        </div>
        <nav className="mobile-menu">
          {visibleItems.map((item) => (
            <NavLink
              key={`m-${item.path}`}
              to={item.path}
              className={({ isActive }) => (isActive ? "menu-link active" : "menu-link")}
            >
              {navLabel(item.path, item.label)}
            </NavLink>
          ))}
        </nav>
        <div className="mobile-drawer-footer">
          {isCreditRole ? <span className="role-badge">{creditLabel}</span> : null}
          {role === "ADMIN" ? <NavLink to="/admin/settings" className="role-badge">{accountLabel}</NavLink> : <span className="role-badge">{accountLabel}</span>}
          <button className="btn btn-secondary" onClick={onLogout}>
            Logout
          </button>
        </div>
      </aside>
      <main className="content">{children}</main>
    </div>
  );
}
