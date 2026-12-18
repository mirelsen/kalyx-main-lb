import type { Role } from "./auth";

export type NavItem = {
  labelKey: string;
  path: string;
  roles: Role[];
};

export const navItems: NavItem[] = [
  { labelKey: "nav.dashboard", path: "/dashboard", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { labelKey: "nav.users", path: "/lines", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { labelKey: "nav.resellers", path: "/resellers", roles: ["ADMIN", "RESELLER"] },
  { labelKey: "nav.streams", path: "/streams", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { labelKey: "nav.vod", path: "/vod", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { labelKey: "nav.series", path: "/series", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { labelKey: "nav.radio", path: "/catalog/radio", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] },
  { labelKey: "nav.bouquets", path: "/bouquets", roles: ["ADMIN"] },
  { labelKey: "nav.tools", path: "/tools", roles: ["ADMIN"] },
  { labelKey: "nav.logs", path: "/logs", roles: ["ADMIN"] },
  { labelKey: "nav.security", path: "/security", roles: ["ADMIN"] },
  { labelKey: "nav.servers", path: "/infrastructure/servers", roles: ["ADMIN"] },
  { labelKey: "nav.proxy", path: "/infrastructure/proxies", roles: ["ADMIN"] },
  { labelKey: "nav.dnsPool", path: "/infrastructure/dns-pool", roles: ["ADMIN"] },
  { labelKey: "nav.ipPool", path: "/infrastructure/ip-pool", roles: ["ADMIN"] },
  { labelKey: "nav.cloudflare", path: "/infrastructure/cloudflare", roles: ["ADMIN", "RESELLER", "SUBRESELLER"] }
];
