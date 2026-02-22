import { NavLink, useNavigate } from "react-router-dom";
import { clearSession, getRole } from "../lib/auth";
import { navItems } from "../lib/navigation";

type AppShellProps = {
  children: React.ReactNode;
};

export default function AppShell({ children }: AppShellProps) {
  const role = getRole();
  const navigate = useNavigate();
  const visibleItems = navItems.filter((item) => item.roles.includes(role));

  const onLogout = () => {
    clearSession();
    navigate("/login");
  };

  return (
    <div className="app-root">
      <header className="top-nav">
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
      <main className="content">{children}</main>
    </div>
  );
}
