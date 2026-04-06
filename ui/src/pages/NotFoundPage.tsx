import { Link } from "react-router-dom";
import { useI18n } from "../i18n";

export default function NotFoundPage() {
  const { t } = useI18n();
  return (
    <div className="card">
      <h1>{t("notFound.title")}</h1>
      <p>{t("notFound.message")}</p>
      <Link to="/dashboard">{t("notFound.backToDashboard")}</Link>
    </div>
  );
}
