import { useNavigation } from "@/suite/ToolHeader";
import { MESSAGES } from "@/i18n/messages";
import catalog from "@/suite/catalog.json";

export function Footer({ showLinks }: { showLinks: boolean }) {
  const { lang, text } = useNavigation();
  const c = MESSAGES[lang].demo;
  const labs = "https://kaicorplabs.com/" + (lang === "en" ? "" : lang + "/");
  return <footer className="tu-footer">
    <div className="tu-wrap">
      <a href={labs}><img src="/kaicorp-mark.png" alt="" width="18" height="18" />
        {c.by} <strong>KaiCorp Labs</strong></a>
      {showLinks && <nav aria-label={text("toolsLabel")}>
        {catalog.services.map(({ slug, url, app_path, name }) => slug === "tabup"
          ? <strong key={slug} aria-current="page">{name}</strong>
          : <a key={slug} href={url + (app_path ?? "/") + "?lang=" + lang}>{name}</a>)}
        <a href={"https://account.kaicorplabs.com/?lang=" + lang}>{text("myAccount")}</a>
        <a href={labs + "privacy/"}>{c.privacy}</a>
      </nav>}
      <a href="https://github.com/Ulzuhan/tabup">{c.source}</a>
    </div>
  </footer>;
}
