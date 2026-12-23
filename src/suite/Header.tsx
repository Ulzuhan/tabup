import type { ReactNode } from "react";

export type Entry = { slug: string; name: string; href: string; description: string; themeLinks?: { mode: string; href: string }[] };
export type Language = { code: string; name: string; href: string };
type Props = {
  current: string;
  name: string;
  brandHref: string;
  brandLabel?: string;
  languageNote?: string;
  sprite: string;
  text: (key: string) => string;
  links: { labs: string; account: string; status: string };
  languages: Language[];
  language: string;
  entries: Entry[];
  native?: boolean;
  themeOptions?: ReactNode;
  logo?: ReactNode;
  /** Product controls such as search, shown once outside the compact menu. */
  center?: ReactNode;
  sections?: ReactNode;
  actions?: ReactNode;
  onLanguage?: (code: string) => void;
};

/** All URLs come from the host. The build also renders this component into
 * native HTML for the static site and Account's Go templates. */
export function Header({current, name, brandHref, brandLabel, languageNote, sprite, text, links, languages,
  language, entries, center, sections, actions, native, themeOptions, logo, onLanguage}: Props) {
  const icon = (kind: string) =>
    <svg aria-hidden="true" focusable="false" width="18" height="18" className="kn-icon"><use href={sprite+"#"+kind}/></svg>;
  const badge = (slug: string) =>
    <span className="kn-badge" data-product={slug} aria-hidden="true">
      {slug === "trippanel" ? "tp" : slug === "labs" ? "K" : icon(slug === "account" ? "user" : slug)}
    </span>;
  const Switch = native ? "div" : "details";
  return <header className="kn" lang={language} data-kc-version="0.2.2">
    <div className="kn-bar">
      {entries.length > 0 && <Switch className="kn-switch">
        {native ? <button type="button" className="kn-trigger" popoverTarget="kc-app-switcher" aria-label={text("apps")} aria-controls="kc-app-switcher">{icon("grid")}</button> :
        <summary className="kn-trigger" aria-label={text("apps")} aria-controls="kc-app-switcher">{icon("grid")}</summary>}
        <nav id="kc-app-switcher" popover={native ? "auto" : undefined} className="kn-pop" aria-label={text("apps")}>
          <div className="kn-caption"><strong>KaiCorp Labs</strong><span>{text("applications")}</span>
            <button type="button" data-kn-close="" popoverTarget={native ? "kc-app-switcher" : undefined} popoverTargetAction={native ? "hide" : undefined} aria-label={text("close")}>×</button>
          </div>
          <ul className="kc-switcher-list">{entries.map(item =>
            <li key={item.slug}>{(item.themeLinks ?? [{ mode: "", href: item.href }]).map(({mode,href}) =>
            <a key={mode} href={href} className="kc-switcher-link" data-kn-for-theme={mode || undefined}
              aria-current={current === item.slug ? "page" : undefined}>
              {badge(item.slug)}
              <span className="kn-label"><span>{item.name}</span><span className="kc-switcher-desc">{item.description}</span></span>
              {item.slug === current && <span aria-hidden="true" className="kn-check">✓</span>}
            </a>)}</li>)}</ul>
          <div className="kn-foot">
            <a href={links.labs} aria-current={current==="labs" ? "page" : undefined}>{icon("server")}KaiCorp Labs</a>
            <a href={links.account} aria-current={current==="account" ? "page" : undefined}>{icon("user")}{text("myAccount")}</a>
            <a href={links.status}>{icon("statusdrop")}{text("statusShort")}</a>
          </div>
        </nav>
      </Switch>}
      <a href={brandHref} className="kn-brand" aria-label={brandLabel ?? name}>{logo ?? badge(current)}
        <span>{current === "account" ? <><span className="kn-prefix">KaiCorp </span>Account</> :
          current==="labs" ? <>KaiCorp <em>Labs</em></> : name}</span>
      </a>
      <div className="kn-mid">
        {center}{sections}
        {sections && <details className="kn-local">
          <summary aria-label={text("navigation")}>
            <svg className="kn-icon" aria-hidden="true" viewBox="0 0 24 24" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round">
              <path d="M3 6h18M3 12h18M3 18h18"/>
            </svg>
          </summary>
          <div className="kn-pop">{sections}</div>
        </details>}
      </div>
      <div className="kn-controls">
        {languages.length > 0 && <details className="kn-languages">
          <summary aria-label={text("language")+" · "+language.toUpperCase()}>{language.toUpperCase()}{icon("next")}</summary>
          <div className="kn-pop">{languages.map(l =>
            <a key={l.code} lang={l.code} hrefLang={l.code} href={l.href} aria-current={l.code===language ? "page" : undefined}
              onClick={onLanguage ? e=>{e.preventDefault(); const menu=e.currentTarget.closest("details"); if(menu){menu.open=false; menu.querySelector("summary")?.focus({preventScroll:true})} onLanguage(l.code)} : undefined}>{l.name}</a>
          )}{languageNote && <small>{languageNote}</small>}</div>
        </details>}
        <details className="kn-theme">
          <summary aria-label={text("appearance")}>{icon("sun")}{icon("moon")}</summary>
          <div className="kn-pop">{themeOptions ?? ["system","light","dark"].map(mode=>
            <button type="button" key={mode} data-kn-mode={mode}>{text(mode)}</button>)}</div>
        </details>
        {actions}
      </div>
    </div>
  </header>;
}
