import { useNavigate } from "react-router-dom";
import PageHeader from "../components/PageHeader";

export default function SecurityPage() {
  const navigate = useNavigate();

  return (
    <>
      <PageHeader title="Security" />
      <section className="card">
        <p className="page-note">
          Security center for admin actions. Migration history and token revocation remain available here.
        </p>
        <div className="actions">
          <button className="btn btn-primary" type="button" onClick={() => navigate("/security/gateway")}>
            Open Gateway Security Layer
          </button>
          <button className="btn btn-secondary" type="button" onClick={() => navigate("/infrastructure/migrations")}>
            Open Migrations
          </button>
          <button className="btn btn-secondary" type="button" onClick={() => navigate("/admin/revocations")}>
            Open Revocations
          </button>
        </div>
      </section>
    </>
  );
}
