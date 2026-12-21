export type DeliveryServerRef = {
  id: string;
  name?: string;
  role?: string;
  delivery_node_id?: number;
};

export function isDeliveryServer(item: DeliveryServerRef): boolean {
  const id = String(item.id || "");
  if (id.startsWith("lb:")) return true;
  return String(item.role || "").toUpperCase() === "MAIN" && Number(item.delivery_node_id || 0) > 0;
}

export function deliveryNodeNumericId(item: DeliveryServerRef): number {
  const fromMain = Number(item.delivery_node_id || 0);
  if (fromMain > 0) return fromMain;
  return Number(String(item.id || "").replace("lb:", "")) || 0;
}

export function deliveryServerOptionId(item: DeliveryServerRef): string {
  const numeric = deliveryNodeNumericId(item);
  return numeric > 0 ? `lb:${numeric}` : String(item.id || "");
}
