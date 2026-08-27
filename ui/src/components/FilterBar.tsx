type FilterBarProps = {
  children: React.ReactNode;
  className?: string;
};

export default function FilterBar({ children, className }: FilterBarProps) {
  return <div className={["filter-bar", className].filter(Boolean).join(" ")}>{children}</div>;
}
