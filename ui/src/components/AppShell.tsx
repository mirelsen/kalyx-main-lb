import { useEffect, useState } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { clearSession, getRole } from "../lib/auth";
import { navItems } from "../lib/navigation";

type AppShellProps = {
  children: React.ReactNode;
};

export default function AppShell({ children }: AppShellProps) {
  const role = getRole();
  const navigate = useNavigate();
  const location = useLocation();
  const visibleItems = navItems.filter((item) => item.roles.includes(role));
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

  useEffect(() => {
    setMobileMenuOpen(false);
  }, [location.pathname]);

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
        <div className="brand">Kalyx</div>
        <nav className="menu">
          {visibleItems.map((item) => (
            <NavLink
              key={item.path}
              to={item.path}
              className={({ isActive }) => (isActive ? "menu-link active" : "menu-link")}
            >
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="nav-actions">
          <span className="role-badge">{role}</span>
          <button className="btn btn-secondary" onClick={onLogout}>
            Logout
          </button>
        </div>
      </header>
      {mobileMenuOpen ? <button className="mobile-overlay" type="button" aria-label="Close menu" onClick={() => setMobileMenuOpen(false)} /> : null}
      <aside className={`mobile-drawer ${mobileMenuOpen ? "open" : ""}`} aria-hidden={!mobileMenuOpen}>
        <div className="mobile-drawer-header">
          <div className="brand">Kalyx</div>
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
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="mobile-drawer-footer">
          <span className="role-badge">{role}</span>
          <button className="btn btn-secondary" onClick={onLogout}>
            Logout
          </button>
        </div>
      </aside>
      <main className="content">{children}</main>
    </div>
  );
}
