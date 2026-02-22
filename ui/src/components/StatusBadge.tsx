type StatusBadgeProps = {
  value: string;
};

export default function StatusBadge({ value }: StatusBadgeProps) {
  const normalized = value.toUpperCase();
  const display = normalized === "ACTIVE" ? "ONLINE" : normalized;
  return <span className={`status status-${display.toLowerCase()}`}>{display}</span>;
}
