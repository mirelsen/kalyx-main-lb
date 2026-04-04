import type { Role } from "./auth";

export type NavItem = {
  label: string;
  path: string;
  roles: Role[];
};

export const navItems: NavItem[] = [
  { label: "Dashboard", path: "/dashboard", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { label: "Streams", path: "/streams", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { label: "Users", path: "/lines", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { label: "Resellers", path: "/resellers", roles: ["ADMIN", "RESELLER"] },
  { label: "VOD", path: "/vod", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { label: "Series", path: "/series", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { label: "Radio", path: "/catalog/radio", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { label: "Bouquets", path: "/bouquets", roles: ["ADMIN"] },
  { label: "Tools", path: "/tools", roles: ["ADMIN"] },
  { label: "Logs", path: "/logs", roles: ["ADMIN"] },
  { label: "Security", path: "/security", roles: ["ADMIN"] },
  { label: "Servers", path: "/infrastructure/servers", roles: ["ADMIN"] },
  { label: "Proxy", path: "/infrastructure/proxies", roles: ["ADMIN"] },
  { label: "DNS Pool", path: "/infrastructure/dns-pool", roles: ["ADMIN"] },
  { label: "IP Pool", path: "/infrastructure/ip-pool", roles: ["ADMIN"] }
];
