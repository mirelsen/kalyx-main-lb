import { useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { useI18n } from "../i18n";

const labelKeys: Record<string, string> = {
  channels: "catalog.labels.channels",
  movies: "catalog.labels.movies",
  series: "catalog.labels.series",
  episodes: "catalog.labels.episodes",
  radio: "catalog.labels.radio",
  resellers: "catalog.labels.resellers",
  restreams: "catalog.labels.restreams"
};

export default function CatalogPage() {
  const { t } = useI18n();
  const { type = "channels" } = useParams();
  const title = t(labelKeys[type] ?? "catalog.title");

  return (
    <>
      <PageHeader title={title} />
      <section className="card">
        <p className="page-note">
          {t("catalog.description")}
        </p>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("catalog.columns.name")}</th>
                <th>{t("catalog.columns.status")}</th>
                <th>{t("catalog.columns.category")}</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td colSpan={3}>{t("catalog.empty.noData")}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
