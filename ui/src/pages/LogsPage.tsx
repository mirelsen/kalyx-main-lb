import PageHeader from "../components/PageHeader";

export default function LogsPage() {
  return (
    <>
      <PageHeader title="Logs" />
      <section className="card">
        <p className="page-note">
          Logs placeholder. We can add API/LB filters, time range and search in a dedicated step.
        </p>
      </section>
    </>
  );
}
