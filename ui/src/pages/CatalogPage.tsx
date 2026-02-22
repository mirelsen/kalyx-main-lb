import { useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";

const labels: Record<string, string> = {
  channels: "Channels",
  movies: "Movies",
  series: "Series",
  episodes: "Episodes",
  radio: "Radio Stations",
  resellers: "Resellers",
  restreams: "Restream URLs"
};

export default function CatalogPage() {
  const { type = "channels" } = useParams();
  const title = labels[type] ?? "Catalog";

  return (
    <>
      <PageHeader title={title} />
      <section className="card">
        <p className="page-note">
          This section is ready for API wiring. Dashboard cards already route here so mobile/desktop navigation stays
          consistent.
        </p>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Name</th>
                <th>Status</th>
                <th>Category</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td colSpan={3}>No data available yet.</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
