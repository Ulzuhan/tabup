import { useRef, useState, type FormEvent } from "react";
import { Check, Plus } from "lucide-react";
import { CURRENCIES, type TripKind } from "@/lib/types";
import { useServerError } from "@/i18n/provider";
import { writeHeaders } from "@/lib/write-queue";
import type { SessionUser } from "@/components/account-menu";
import { useLang, useT, intl } from "./i18n";
import { art, covers, type Cover, type Group } from "./model";
import { Actions, kinds, types } from "./ui";

function Codes({
  code,
  change,
}: {
  code: string;
  change: (x: string) => void;
}) {
  const lang = useLang(),
    df = new Intl.DisplayNames(intl[lang], { type: "currency" });
  return (
    <select
      name="currency"
      value={code}
      onChange={(e) => change(e.target.value)}
    >
      {CURRENCIES.map(({ code }) => (
        <option key={code} value={code}>
          {code} · {df.of(code) ?? code}
        </option>
      ))}
    </select>
  );
}
export function Covers({
  value,
  change,
}: {
  value: Cover;
  change: (v: Cover) => void;
}) {
  const t = useT();
  return (
    <fieldset className="choose-cover">
      <legend>{t("pic")}</legend>
      <div>
        {covers.map((c) => (
          <button
            aria-label={t(c)}
            key={c}
            type="button"
            aria-pressed={value === c}
            onClick={() => change(c)}
          >
            <img src={art(c)} alt="" />
            {value === c && <Check size={16} />}
          </button>
        ))}
      </div>
    </fieldset>
  );
}
export function CoverPicker({
  g,
  save,
  cancel,
  busy,
}: {
  busy: boolean;
  g: Group;
  save: (item: Cover) => void;
  cancel: () => void;
}) {
  const [value, set] = useState(g.cover),
    t = useT();
  return (
    <div className="stack">
      <img className="detail-art" src={art(value)} alt="" />
      <Covers value={value} change={set} />
      <small className="hint">{t("soloCover")}</small>
      <Actions cancel={cancel}>
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => save(value)}
        >
          {t("save")}
        </button>
      </Actions>
    </div>
  );
}

export function NewGroup({
  me,
  created,
  cancel,
}: {
  me: SessionUser;
  created: (id: string) => Promise<void>;
  cancel: () => void;
}) {
  const t = useT(),
    serverError = useServerError();
  const [label, setLabel] = useState(""),
    [members, setMembers] = useState(""),
    [kind, setKind] = useState<TripKind>("trip"),
    [cover, setCover] = useState<Cover>("peaks"),
    [code, setCode] = useState(me.defaultCurrency || "EUR"),
    [error, setError] = useState(""),
    [pending, setPending] = useState(false);
  const sending = useRef(false);
  const people = members
    .split(",")
    .map((n) => n.trim())
    .filter(Boolean);
  const valid =
    people.length <= 10 &&
    people.every((n) => n.length <= 50) &&
    new Set([me.name, ...people].map((n) => n.trim().toLowerCase())).size ===
      people.length + 1;
  const ready = !!label.trim() && valid && !pending;
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!ready || sending.current) return;
    sending.current = true;
    setPending(true);
    setError("");
    try {
      const res = await fetch("/api/trips", {
        method: "POST",
        headers: writeHeaders(me.id),
        body: JSON.stringify({
          name: label.trim(),
          kind,
          currency: code,
          cover,
          members: people.map((name) => ({ name })),
        }),
      });
      const data = await res.json();
      if (!res.ok || !data.id) setError(serverError(data, "createTrip.failed"));
      else await created(data.id);
    } catch {
      setError(t("saveFailure"));
    } finally {
      sending.current = false;
      setPending(false);
    }
  }
  return (
    <form className="stack form-body" onSubmit={submit}>
      <label>
        {t("publicName")}
        <input
          required
          name="name"
          maxLength={100}
          placeholder={t("nameExample")}
          value={label}
          onChange={(e) => setLabel(e.target.value)}
        />
      </label>
      <fieldset>
        <legend>{t("type")}</legend>
        <div className="kind-choices">
          {types.map((k) => {
            const Icon = kinds[k];
            return (
              <button
                key={k}
                type="button"
                aria-pressed={kind === k}
                onClick={() => {
                  setKind(k);
                  setCover(
                    (
                      {
                        trip: "peaks",
                        couple: "cove",
                        home: "loft",
                        other: "forest",
                      } as const
                    )[k],
                  );
                }}
              >
                <Icon size={17} />
                {t(k)}
              </button>
            );
          })}
        </div>
      </fieldset>
      <label>
        {t("mainCurrency")}
        <Codes code={code} change={setCode} />
      </label>
      <label>
        {t("people")}
        <input
          type="text"
          name="people"
          maxLength={520}
          placeholder={t("names")}
          value={members}
          onChange={(e) => setMembers(e.target.value)}
        />
        <small className={valid ? "hint" : "error"}>
          {t(valid ? "includesYou" : "invalidPeople")}
        </small>
      </label>
      <Covers value={cover} change={setCover} />
      <small className="hint">{t("soloCover")}</small>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      <Actions cancel={cancel}>
        <button className="primary" disabled={!ready}>
          <Plus size={16} />
          {t("create")}
        </button>
      </Actions>
    </form>
  );
}
