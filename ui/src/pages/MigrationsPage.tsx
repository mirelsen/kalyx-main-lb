import { useEffect, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiGet } from "../lib/api";

type Migration = {
  version: string;
  applied_at: string;
};

type MigrationsPageProps = {
  embedded?: boolean;
};

export default function MigrationsPage({ embedded = false }: MigrationsPageProps = {}) {
  const [items, setItems] = useState<Migration[]>([]);
  const [error, setError] = useState("");

  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        const resp = await apiGet<{ items: Migration[] }>("/api/admin/migrations");
        if (!mounted) return;
        setItems(resp.items ?? []);
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : "Failed to load migrations");
      }
    }
    void load();
    return () => {
      mounted = false;
    };
  }, []);

  return (
    <>
      {!embedded ? <PageHeader title="Migrations History" /> : null}
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        <table className="table">
          <thead>
            <tr>
              <th>Version</th>
              <th>Applied At</th>
            </tr>
          </thead>
          <tbody>
            {items.map((migration) => (
              <tr key={migration.version}>
                <td>{migration.version}</td>
                <td>{migration.applied_at}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>
    </>
  );
}
