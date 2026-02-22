type StatusBadgeProps = {
  value: string;
};

export default function StatusBadge({ value }: StatusBadgeProps) {
  const normalized = value.toUpperCase();
  return <span className={`status status-${normalized.toLowerCase()}`}>{normalized}</span>;
}
