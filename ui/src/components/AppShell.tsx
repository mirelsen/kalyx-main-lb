import { useEffect, useState } from "react";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { apiGet, apiPost } from "../lib/api";
import { clearSession, getAdminIconDataURL, getAdminLogoutNever, getAdminLogoutTimeoutMinutes, getRole, getSession, setAdminIconDataURL, setAdminLogoutNever, setAdminLogoutTimeoutMinutes } from "../lib/auth";
import { Locale, SUPPORTED_LOCALES, useI18n } from "../i18n";
import AccountTelegramCard from "./AccountTelegramCard";
import { navItems } from "../lib/navigation";
import { getHomePathForUI } from "../lib/uiMode";
import { useUIMode } from "../hooks/useUIMode";
import kalyxLogo from "../assets/kalyx-logo.png";
import NewsTicker from "./NewsTicker";

type AppShellProps = {
  children: React.ReactNode;
};

export default function AppShell({ children }: AppShellProps) {
  const { locale, setLocale, t } = useI18n();
  const role = getRole();
  const navigate = useNavigate();
  const location = useLocation();
  const { isMobileUI, forceDesktop, forceMobile, preference } = useUIMode();
  const visibleItems = navItems.filter((item) => item.roles.includes(role));
  const mobilePrimaryItems = visibleItems.filter((item) => item.path === "/lines" || item.path === "/resellers");
  const navLabel = (path: string, labelKey: string) => {
    if (role === "RESELLER" && path === "/resellers") return t("nav.subresellers");
    return t(labelKey);
  };
  const session = getSession();
  const accountLabel = String(session?.username || "").trim() || t(`roles.${String(role).toLowerCase()}`);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [adminIcon, setAdminIcon] = useState(getAdminIconDataURL());
  const [adminLogoutNever, setAdminLogoutNeverState] = useState(getAdminLogoutNever());
  const [adminLogoutMinutes, setAdminLogoutMinutesState] = useState(getAdminLogoutTimeoutMinutes());
  const [creditBalance, setCreditBalance] = useState<number | null>(null);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const [mainUpdate, setMainUpdate] = useState<{
    running_version?: string;
    remote_version?: string;
    update_needed?: boolean;
    updating?: boolean;
    last_error?: string;
    check_error?: string;
  } | null>(null);
  const [mainUpdateBusy, setMainUpdateBusy] = useState(false);
  const isCreditRole = role === "RESELLER" || role === "SUBRESELLER";
  const creditLabel =
    creditBalance == null || !Number.isFinite(creditBalance) ? t("common.credits", { value: "-" }) : t("common.credits", { value: creditBalance.toFixed(2) });

  useEffect(() => {
    document.documentElement.classList.toggle("mobile-ui", isMobileUI);
    document.body.classList.toggle("mobile-ui", isMobileUI);
    return () => {
      document.documentElement.classList.remove("mobile-ui");
      document.body.classList.remove("mobile-ui");
    };
  }, [isMobileUI]);

  useEffect(() => {
    setMobileMenuOpen(false);
  }, [location.pathname]);

  useEffect(() => {
    if (!isMobileUI) return;
    if (location.pathname === "/" || location.pathname === "/dashboard") {
      navigate(getHomePathForUI("mobile"), { replace: true });
    }
  }, [isMobileUI, location.pathname, navigate]);

  useEffect(() => {
    if (role !== "ADMIN") return;
    void (async () => {
      try {
        const resp = await apiGet<{ logout_timeout_minutes?: number; logout_never?: boolean; icon_data_url?: string }>("/api/admin/profile");
        const timeout = Number(resp.logout_timeout_minutes ?? 30);
        if (Number.isFinite(timeout)) {
          setAdminLogoutTimeoutMinutes(timeout);
          setAdminLogoutMinutesState(getAdminLogoutTimeoutMinutes());
        }
        const never = Boolean(resp.logout_never);
        setAdminLogoutNever(never);
        setAdminLogoutNeverState(never);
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

  const endSession = () => {
    void apiPost("/api/auth/logout", {})
      .catch(() => undefined)
      .finally(() => {
        clearSession();
        navigate("/login");
      });
  };

  useEffect(() => {
    const onExpired = () => {
      clearSession();
      navigate("/login");
    };
    const onAdminSessionSettings = () => {
      setAdminLogoutNeverState(getAdminLogoutNever());
      setAdminLogoutMinutesState(getAdminLogoutTimeoutMinutes());
    };
    window.addEventListener("kalyx-session-expired", onExpired);
    window.addEventListener("kalyx-admin-session-settings", onAdminSessionSettings);
    return () => {
      window.removeEventListener("kalyx-session-expired", onExpired);
      window.removeEventListener("kalyx-admin-session-settings", onAdminSessionSettings);
    };
  }, [navigate]);

  useEffect(() => {
    if (role === "ADMIN" && adminLogoutNever) {
      return;
    }
    const minutes = role === "ADMIN" ? adminLogoutMinutes : 30;
    const timeoutMs = Math.max(1, minutes) * 60_000;
    let timer: number | null = null;
    const touch = () => {
      if (timer !== null) {
        window.clearTimeout(timer);
      }
      timer = window.setTimeout(() => {
        endSession();
      }, timeoutMs);
    };
    touch();
    const events: Array<keyof WindowEventMap> = ["mousemove", "mousedown", "keydown", "touchstart", "scroll"];
    events.forEach((evt) => window.addEventListener(evt, touch, { passive: true }));
    return () => {
      if (timer !== null) window.clearTimeout(timer);
      events.forEach((evt) => window.removeEventListener(evt, touch));
    };
  }, [navigate, location.pathname, role, adminLogoutNever, adminLogoutMinutes]);

  const onLanguageChange = (value: string) => {
    if (!SUPPORTED_LOCALES.includes(value as Locale)) return;
    setLocale(value as Locale);
  };

  const onLogout = () => {
    endSession();
  };

  useEffect(() => {
    if (role !== "ADMIN") return;
    let cancelled = false;
    const loadMainUpdate = async () => {
      try {
        const resp = await apiGet<{
          running_version?: string;
          remote_version?: string;
          update_needed?: boolean;
          updating?: boolean;
          last_error?: string;
          check_error?: string;
        }>("/api/admin/main/update");
        if (!cancelled) setMainUpdate(resp);
      } catch {
        // The panel can be briefly unavailable while MAIN restarts.
      }
    };
    void loadMainUpdate();
    const timer = window.setInterval(() => {
      void loadMainUpdate();
    }, mainUpdateBusy || mainUpdate?.updating ? 3000 : 30000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [role, mainUpdateBusy, mainUpdate?.updating]);

  const onMainUpdate = async () => {
    if (role !== "ADMIN" || mainUpdateBusy || mainUpdate?.updating || !mainUpdate?.update_needed) return;
    const version = String(mainUpdate.remote_version || mainUpdate.running_version || "").trim();
    if (!(await showConfirmDialog(t("app.mainUpdate.confirm", { version })))) return;
    try {
      setMainUpdateBusy(true);
      await apiPost("/api/admin/main/update", {});
      for (let attempt = 0; attempt < 120; attempt += 1) {
        await new Promise((resolve) => window.setTimeout(resolve, 3000));
        try {
          const resp = await apiGet<{
            running_version?: string;
            remote_version?: string;
            update_needed?: boolean;
            updating?: boolean;
            last_error?: string;
          }>("/api/admin/main/update");
          setMainUpdate(resp);
          if (!resp.updating && !resp.update_needed) {
            window.location.reload();
            return;
          }
          if (!resp.updating && resp.last_error) {
            window.alert(resp.last_error);
            return;
          }
        } catch {
          // Reconcile restarts the API and UI.
        }
      }
    } catch (err) {
      window.alert(err instanceof Error ? err.message : t("app.mainUpdate.failed"));
    } finally {
      setMainUpdateBusy(false);
    }
  };

  const mainUpdateLabel = (() => {
    if (mainUpdateBusy || mainUpdate?.updating) return t("app.mainUpdate.updating");
    const version = String((mainUpdate?.update_needed ? mainUpdate.remote_version : mainUpdate?.running_version) || mainUpdate?.running_version || "").trim();
    const state = mainUpdate?.update_needed ? t("app.mainUpdate.needed") : t("app.mainUpdate.current");
    return version ? `${version} · ${state}` : state;
  })();

  const mainUpdateButton =
    role === "ADMIN" ? (
      <button
        className={`btn btn-secondary btn-mini main-update-btn${mainUpdate?.update_needed ? " needed" : ""}`}
        type="button"
        disabled={mainUpdateBusy || Boolean(mainUpdate?.updating) || !mainUpdate?.update_needed}
        title={mainUpdate?.last_error || mainUpdate?.check_error || mainUpdate?.running_version || ""}
        onClick={() => void onMainUpdate()}
      >
        {mainUpdateLabel}
      </button>
    ) : null;

  if (isMobileUI) {
    return (
      <div className="app-root mobile-ui">
        <header className="mobile-topbar">
          <div className="brand">
            <img src={kalyxLogo} alt="Kalyx" className="brand-logo brand-logo-mobile" />
          </div>
          <NewsTicker compact />
          <div className="mobile-topbar-actions">
            {mainUpdateButton}
            {isCreditRole ? <span className="role-badge">{creditLabel}</span> : null}
            <button className="btn btn-secondary btn-mini" type="button" onClick={() => forceDesktop()}>
              {t("app.switchToDesktop")}
            </button>
            <button className="btn btn-secondary btn-mini" type="button" onClick={onLogout}>
              {t("common.logout")}
            </button>
          </div>
        </header>
        <main className="content mobile-content"><AccountTelegramCard />{children}</main>
        {dialogElement}
        <nav className="mobile-bottom-nav" aria-label={t("app.mobileNav")}>
          {mobilePrimaryItems.map((item) => (
            <NavLink
              key={`mb-${item.path}`}
              to={item.path}
              className={({ isActive }) => (isActive ? "mobile-bottom-link active" : "mobile-bottom-link")}
            >
              {navLabel(item.path, item.labelKey)}
            </NavLink>
          ))}
          <button className="mobile-bottom-link" type="button" onClick={() => setMobileMenuOpen(true)}>
            {t("app.more")}
          </button>
        </nav>
        {mobileMenuOpen ? <button className="mobile-overlay" type="button" aria-label={t("app.closeMenu")} onClick={() => setMobileMenuOpen(false)} /> : null}
        <aside className={`mobile-drawer ${mobileMenuOpen ? "open" : ""}`} aria-hidden={!mobileMenuOpen}>
          <div className="mobile-drawer-header">
            <strong>{accountLabel}</strong>
            <button className="btn btn-secondary btn-mini" type="button" onClick={() => setMobileMenuOpen(false)}>
              {t("common.close")}
            </button>
          </div>
          <nav className="mobile-menu">
            {visibleItems.map((item) => (
              <NavLink
                key={`mm-${item.path}`}
                to={item.path}
                className={({ isActive }) => (isActive ? "menu-link active" : "menu-link")}
              >
                {navLabel(item.path, item.labelKey)}
              </NavLink>
            ))}
          </nav>
          <div className="mobile-drawer-footer">
            <label className="field">
              <span>{t("common.language")}</span>
              <select className="input" value={locale} onChange={(e) => onLanguageChange(e.target.value)}>
                {SUPPORTED_LOCALES.map((option) => (
                  <option key={option} value={option}>
                    {t(`common.language.${option}`)}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-primary" type="button" onClick={() => { forceDesktop(); setMobileMenuOpen(false); }}>
              {t("app.switchToDesktop")}
            </button>
            {preference !== "auto" ? (
              <button className="btn btn-secondary" type="button" onClick={() => { forceMobile(); setMobileMenuOpen(false); }}>
                {t("app.keepMobile")}
              </button>
            ) : null}
            <button className="btn btn-secondary" type="button" onClick={onLogout}>
              {t("common.logout")}
            </button>
          </div>
        </aside>
      </div>
    );
  }

  return (
    <div className="app-root">
      <header className="top-nav">
        <button
          className="mobile-menu-btn"
          type="button"
          aria-label={t("app.toggleMenu")}
          onClick={() => setMobileMenuOpen((prev) => !prev)}
        >
          <span />
          <span />
          <span />
        </button>
        <div className="brand">
          <img src={kalyxLogo} alt="Kalyx" className="brand-logo" />
        </div>
        <div className="nav-main">
          <NewsTicker />
          <div className="nav-actions">
            {mainUpdateButton}
            <button className="btn btn-secondary btn-mini" type="button" onClick={() => forceMobile()}>
              {t("app.switchToMobile")}
            </button>
            <label className="field" style={{ marginBottom: 0 }}>
              <span style={{ display: "none" }}>{t("common.language")}</span>
              <select
                className="input"
                value={locale}
                onChange={(e) => onLanguageChange(e.target.value)}
                aria-label={t("common.language")}
                style={{ minWidth: 120 }}
              >
                {SUPPORTED_LOCALES.map((option) => (
                  <option key={option} value={option}>
                    {t(`common.language.${option}`)}
                  </option>
                ))}
              </select>
            </label>
            {role === "ADMIN" && adminIcon ? <img src={adminIcon} alt="admin icon" style={{ width: 26, height: 26, borderRadius: 6, objectFit: "cover" }} /> : null}
            {isCreditRole ? <span className="role-badge">{creditLabel}</span> : null}
            {role === "ADMIN" ? <NavLink to="/admin/settings" className="role-badge">{accountLabel}</NavLink> : <span className="role-badge">{accountLabel}</span>}
            <button className="btn btn-secondary" onClick={onLogout}>
              {t("common.logout")}
            </button>
          </div>
          <nav className="menu">
            {visibleItems.map((item) => (
              <NavLink
                key={item.path}
                to={item.path}
                className={({ isActive }) => (isActive ? "menu-link active" : "menu-link")}
              >
                {navLabel(item.path, item.labelKey)}
              </NavLink>
            ))}
          </nav>
        </div>
      </header>
      {mobileMenuOpen ? <button className="mobile-overlay" type="button" aria-label={t("app.closeMenu")} onClick={() => setMobileMenuOpen(false)} /> : null}
      <aside className={`mobile-drawer ${mobileMenuOpen ? "open" : ""}`} aria-hidden={!mobileMenuOpen}>
        <div className="mobile-drawer-header">
          <div className="brand">
            <img src={kalyxLogo} alt="Kalyx" className="brand-logo brand-logo-mobile" />
          </div>
          <button className="btn btn-secondary btn-mini" type="button" onClick={() => setMobileMenuOpen(false)}>
            {t("common.close")}
          </button>
        </div>
        <nav className="mobile-menu">
          {visibleItems.map((item) => (
            <NavLink
              key={`m-${item.path}`}
              to={item.path}
              className={({ isActive }) => (isActive ? "menu-link active" : "menu-link")}
            >
              {navLabel(item.path, item.labelKey)}
            </NavLink>
          ))}
        </nav>
        <div className="mobile-drawer-footer">
          {isCreditRole ? <span className="role-badge">{creditLabel}</span> : null}
          {role === "ADMIN" ? <NavLink to="/admin/settings" className="role-badge">{accountLabel}</NavLink> : <span className="role-badge">{accountLabel}</span>}
          <button className="btn btn-primary" type="button" onClick={() => { forceMobile(); setMobileMenuOpen(false); }}>
            {t("app.switchToMobile")}
          </button>
          <button className="btn btn-secondary" onClick={onLogout}>
            {t("common.logout")}
          </button>
        </div>
      </aside>
      <main className="content"><AccountTelegramCard />{children}</main>
      {dialogElement}
    </div>
  );
}
