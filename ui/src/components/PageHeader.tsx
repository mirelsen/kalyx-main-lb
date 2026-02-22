type PageHeaderProps = {
  title: string;
  rightSlot?: React.ReactNode;
};

export default function PageHeader({ title, rightSlot }: PageHeaderProps) {
  return (
    <div className="page-header">
      <h1>{title}</h1>
      {rightSlot ? <div>{rightSlot}</div> : null}
    </div>
  );
}
