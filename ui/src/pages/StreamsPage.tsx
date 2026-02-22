import { useMemo } from "react";
import { useSearchParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";

type StreamRow = {
  id: number;
  name: string;
  state: "ONLINE" | "OFFLINE";
  bitrate: string;
  node: string;
};

const streamItems: StreamRow[] = [];

export default function StreamsPage() {
  const [params] = useSearchParams();
  const state = (params.get("state") ?? "all").toUpperCase();
  const title = state === "ONLINE" ? "Online Streams" : state === "OFFLINE" ? "Offline Streams" : "Streams";

  const filtered = useMemo(() => {
    if (state !== "ONLINE" && state !== "OFFLINE") return streamItems;
    return streamItems.filter((item) => item.state === state);
  }, [state]);

  return (
    <>
      <PageHeader title={title} />
      <section className="card">
        <div className="kpi-grid compact">
          <article className="card kpi-card">
            <div className="kpi-label">Online Streams</div>
            <div className="kpi-value">{streamItems.filter((item) => item.state === "ONLINE").length}</div>
          </article>
          <article className="card kpi-card">
            <div className="kpi-label">Offline Streams</div>
            <div className="kpi-value">{streamItems.filter((item) => item.state === "OFFLINE").length}</div>
          </article>
        </div>
      </section>
      <section className="card">
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Stream</th>
                <th>State</th>
                <th>Bitrate</th>
                <th>Node</th>
              </tr>
            </thead>
            <tbody>
              {filtered.map((row) => (
                <tr key={row.id}>
                  <td>{row.name}</td>
                  <td>{row.state}</td>
                  <td>{row.bitrate}</td>
                  <td>{row.node}</td>
                </tr>
              ))}
              {filtered.length === 0 ? (
                <tr>
                  <td colSpan={4}>No streams in this filter yet.</td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
