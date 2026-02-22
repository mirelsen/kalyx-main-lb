import type { Role } from "./auth";

export type NavItem = {
  label: string;
  path: string;
  roles: Role[];
};

export const navItems: NavItem[] = [
  { label: "Dashboard", path: "/dashboard", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { label: "Lines", path: "/lines", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { label: "DNS Pool", path: "/infrastructure/dns-pool", roles: ["ADMIN"] },
  { label: "IP Pool", path: "/infrastructure/ip-pool", roles: ["ADMIN"] },
  { label: "Servers", path: "/infrastructure/servers", roles: ["ADMIN"] },
  { label: "Migrations", path: "/infrastructure/migrations", roles: ["ADMIN"] },
  { label: "Revocations", path: "/admin/revocations", roles: ["ADMIN"] }
];
