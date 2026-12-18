import { useEffect, useState } from "react";
import { Navigate, Route, Routes, useLocation } from "react-router-dom";
import AppShell from "./components/AppShell";
import { getRole, refreshProfile, type Role } from "./lib/auth";
import { getHomePathForUI } from "./lib/uiMode";
import CatalogPage from "./pages/CatalogPage";
import BouquetsPage from "./pages/BouquetsPage";
import ConnectionsPage from "./pages/ConnectionsPage";
import DashboardPage from "./pages/DashboardPage";
import CloudflarePage from "./pages/CloudflarePage";
import CloudflareZonePage from "./pages/CloudflareZonePage";
import DNSPoolPage from "./pages/DNSPoolPage";
import IPPoolPage from "./pages/IPPoolPage";
import ProxyPage from "./pages/ProxyPage";
import LinesPage from "./pages/LinesPage";
import LoginPage from "./pages/LoginPage";
import LogsPage from "./pages/LogsPage";
import MigrationsPage from "./pages/MigrationsPage";
import NodesPage from "./pages/NodesPage";
import NotFoundPage from "./pages/NotFoundPage";
import RevocationsPage from "./pages/RevocationsPage";
import ResellersPage from "./pages/ResellersPage";
import SecurityPage from "./pages/SecurityPage";
import GatewaySecurityPage from "./pages/GatewaySecurityPage";
import ServerSettingsPage from "./pages/ServerSettingsPage";
import StreamsPage from "./pages/StreamsPage";
import ToolsPage from "./pages/ToolsPage";
import UserEditPage from "./pages/UserEditPage";
import VodPage from "./pages/VodPage";
import AdminSettingsPage from "./pages/AdminSettingsPage";
import SeriesPage from "./pages/SeriesPage";

function RequireAuth({ children }: { children: React.ReactNode }) {
  const location = useLocation();
  const [state, setState] = useState<"loading" | "in" | "out">("loading");
  useEffect(() => {
    let cancelled = false;
    void refreshProfile().then((ok) => {
      if (!cancelled) setState(ok ? "in" : "out");
    });
    return () => {
      cancelled = true;
    };
  }, []);
  if (state === "loading") {
    return null;
  }
  if (state === "out") {
    return <Navigate to="/login" state={{ from: location.pathname }} replace />;
  }
  return <>{children}</>;
}

function RequireRole({ allowed, children }: { allowed: Role[]; children: React.ReactNode }) {
  const role = getRole();
  if (!allowed.includes(role)) {
    return <Navigate to="/dashboard" replace />;
  }
  return <>{children}</>;
}

function ProtectedApp() {
  return (
    <AppShell>
      <Routes>
        <Route path="/dashboard" element={<DashboardPage />} />
        <Route path="/connections" element={<ConnectionsPage />} />
        <Route
          path="/streams"
          element={
            <RequireRole allowed={["ADMIN", "RESELLER", "SUBRESELLER"]}>
              <StreamsPage />
            </RequireRole>
          }
        />
        <Route path="/vod" element={<VodPage />} />
        <Route path="/series" element={<SeriesPage />} />
        <Route
          path="/bouquets"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <BouquetsPage />
            </RequireRole>
          }
        />
        <Route
          path="/catalog/radio"
          element={
            <RequireRole allowed={["ADMIN", "RESELLER", "SUBRESELLER"]}>
              <StreamsPage pageTitle="Radio" lockedStreamType="radio" />
            </RequireRole>
          }
        />
        <Route path="/catalog/series" element={<Navigate to="/series" replace />} />
        <Route path="/catalog/:type" element={<CatalogPage />} />
        <Route path="/lines" element={<LinesPage />} />
        <Route
          path="/resellers"
          element={
            <RequireRole allowed={["ADMIN", "RESELLER"]}>
              <ResellersPage />
            </RequireRole>
          }
        />
        <Route path="/lines/:id/edit" element={<UserEditPage />} />
        <Route
          path="/tools"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <ToolsPage />
            </RequireRole>
          }
        />
        <Route
          path="/logs"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <LogsPage />
            </RequireRole>
          }
        />
        <Route
          path="/security"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <SecurityPage />
            </RequireRole>
          }
        />
        <Route
          path="/security/gateway"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <GatewaySecurityPage />
            </RequireRole>
          }
        />
        <Route
          path="/admin/settings"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <AdminSettingsPage />
            </RequireRole>
          }
        />
        <Route
          path="/infrastructure/dns-pool"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <DNSPoolPage />
            </RequireRole>
          }
        />
        <Route
          path="/infrastructure/proxies"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <ProxyPage />
            </RequireRole>
          }
        />
        <Route
          path="/infrastructure/ip-pool"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <IPPoolPage />
            </RequireRole>
          }
        />
        <Route
          path="/infrastructure/cloudflare"
          element={
            <RequireRole allowed={["ADMIN", "RESELLER", "SUBRESELLER"]}>
              <CloudflarePage />
            </RequireRole>
          }
        />
        <Route
          path="/infrastructure/cloudflare/zones/:zoneId"
          element={
            <RequireRole allowed={["ADMIN", "RESELLER", "SUBRESELLER"]}>
              <CloudflareZonePage />
            </RequireRole>
          }
        />
        <Route
          path="/infrastructure/servers"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <NodesPage />
            </RequireRole>
          }
        />
        <Route
          path="/infrastructure/servers/:id/settings"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <ServerSettingsPage />
            </RequireRole>
          }
        />
        <Route path="/infrastructure/nodes" element={<Navigate to="/infrastructure/servers" replace />} />
        <Route
          path="/infrastructure/migrations"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <MigrationsPage />
            </RequireRole>
          }
        />
        <Route
          path="/admin/revocations"
          element={
            <RequireRole allowed={["ADMIN"]}>
              <RevocationsPage />
            </RequireRole>
          }
        />
        <Route path="/" element={<Navigate to={getHomePathForUI()} replace />} />
        <Route path="*" element={<NotFoundPage />} />
      </Routes>
    </AppShell>
  );
}

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route
        path="*"
        element={
          <RequireAuth>
            <ProtectedApp />
          </RequireAuth>
        }
      />
    </Routes>
  );
}
