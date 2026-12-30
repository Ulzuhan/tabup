import { useRef, useEffect, useState, useContext, type ReactNode } from "react";
import {
  ZoomIn,
  ZoomOut,
  RotateCw,
  ReceiptText,
  ImagePlus,
  Camera,
  Paperclip,
  ArrowUpRight,
  Check,
  Plus,
  RefreshCcw,
  Trash2,
  Expand,
  Image as PhotoIcon,
} from "lucide-react";
import { type Item, type Ticket, receiptFor } from "./model";
import { dateText } from "./words";
import { useT, useServerError } from "@/i18n/provider";
import { useLocale, Modal, Badge, Next } from "./ui";
import { Panel, ordered, usePanel } from "./panel";

export type Reading = {
  merchant?: string;
  total?: number;
  currency?: string;
  date?: string;
  category?: string;
};

export async function uploadPhoto(id: string, account: string | null, photo: File, scan = false) {
  const form = new FormData();
  form.append("photo", photo);
  const res = await fetch(`/api/trips/${id}/receipt?scan=${scan}`, {
    method: "POST",
    body: form,
    headers: account ? { "X-TabUp-Account": account } : undefined,
  });
  const data = await res.json().catch(() => null);
  if (!res.ok || !data?.receipt) throw data;
  return { ticket: receiptFor(id, data.receipt), reading: data.fields as Reading | null };
}

// Keep the original File for upload and retry, but do not pin a decoded
// 48 MP bitmap in the expense editor or the zoom viewer for the whole edit.
async function preview(photo: File): Promise<Blob> {
  const image = new Image();
  const src = URL.createObjectURL(photo);
  try {
    image.src = src;
    await image.decode();
    const { naturalWidth: w, naturalHeight: h } = image;
    const scale = 1600 / Math.max(w, h);
    if (scale >= 1) return photo;
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(w * scale));
    canvas.height = Math.max(1, Math.round(h * scale));
    try {
      const ctx = canvas.getContext("2d");
      if (!ctx) return photo;
      ctx.imageSmoothingQuality = "high";
      // drawImage applies the EXIF orientation. The local preview never
      // replaces the file sent to TabUp or the sanitised server copy.
      ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
      image.removeAttribute("src");
      const type = photo.type === "image/jpeg" ? "image/jpeg" : "image/png";
      return await new Promise<Blob>((resolve) =>
        canvas.toBlob((blob) => resolve(blob ?? photo), type, 0.92),
      );
    } finally {
      canvas.width = canvas.height = 0;
    }
  } finally {
    image.removeAttribute("src");
    URL.revokeObjectURL(src);
  }
}

function Picture({ ticket, full = false }: { ticket: Ticket; full?: boolean }) {
  const [failed, setFailed] = useState(false);
  const { t } = useLocale();
  return failed ? (
    <span className="photo-failed" title={t("imageUnavailable")}>
      <PhotoIcon />
      <span className={full ? "" : "sr-only"}>{t("imageUnavailable")}</span>
    </span>
  ) : (
    <img
      className="ticket-photo"
      loading={full ? "eager" : "lazy"}
      decoding="async"
      alt={full ? t("photoLabel") : ""}
      src={ticket.url}
      onError={() => setFailed(true)}
    />
  );
}

export function Thumb({ ticket, children }: { ticket: Ticket; children?: ReactNode }) {
  return (
    <span className="thumb">
      <span className="thumb-face">
        <Picture key={ticket.url} ticket={ticket} />
      </span>
      {children}
    </span>
  );
}
export function Viewer({
  ticket: r,
  close,
  item,
}: {
  ticket: Ticket;
  close: () => void;
  item?: Item;
}) {
  const [angle, turn] = useState(0),
    [zoom, scale] = useState(1);
  const { t, money, lang } = useLocale(),
    inspect = useContext(Panel)?.inspect;
  const scene = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = scene.current;
    if (!el) return;
    el.scrollLeft = (el.scrollWidth - el.clientWidth) / 2;
    el.scrollTop = (el.scrollHeight - el.clientHeight) / 2;
  }, [angle, zoom]);
  return (
    <Modal title={t("receipt")} kind="viewer" close={close}>
      <div className="view-frame" tabIndex={0} ref={scene}>
        <div className="zoom-area" style={{ width: zoom * 100 + "%", height: zoom * 100 + "%" }}>
          <div
            className={"rotator" + (angle % 180 ? " sideways" : "")}
            style={
              {
                transform: `rotate(${angle}deg)`,
                "--scale": zoom,
              } as React.CSSProperties
            }
          >
            <Picture ticket={r} full />
          </div>
        </div>
      </div>
      <div className="tools-row">
        <span className="tag">{t("photoLabel")}</span>
        <button
          className="icon-only"
          aria-label={t("zoomOut")}
          disabled={zoom === 1}
          onClick={() => scale((n) => n - 0.5)}
        >
          <ZoomOut />
        </button>
        <button
          className="icon-only"
          aria-label={t("zoomIn")}
          disabled={zoom >= 3}
          onClick={() => scale((n) => n + 0.5)}
        >
          <ZoomIn />
        </button>
        <button
          className="icon-only"
          aria-label={t("rotate")}
          onClick={() => turn((n) => (n + 90) % 360)}
        >
          <RotateCw />
        </button>
      </div>
      {item ? (
        <div className="view-link">
          <Badge cat={item.cat} />
          <div className="grow">
            <strong>{item.description}</strong>
            <small>
              {money(item.price, item.currency)} · {dateText(lang, item.day, true)}
            </small>
          </div>
          <button
            className="link"
            onClick={() => {
              close();
              inspect?.(item);
            }}
          >
            {t("viewExpense")}
            <ArrowUpRight size={16} />
          </button>
        </div>
      ) : null}
    </Modal>
  );
}
export function AttachField({
  ticket,
  update,
  disabled,
  loading,
  setLoading,
  account,
  tripId,
  mismatch,
}: {
  ticket?: Ticket;
  update: (ticket?: Ticket, reading?: Reading) => void;
  disabled: boolean;
  loading: boolean;
  setLoading: (yes: boolean) => void;
  account: string | null;
  tripId: string;
  mismatch: boolean;
}) {
  const { t } = useLocale(),
    legacy = useT(),
    serverError = useServerError();
  const [over, hover] = useState(false),
    [view, look] = useState(false),
    [error, fail] = useState(""),
    [ocr, engine] = useState<"off" | "local" | "cloud">("off");
  const picker = useRef<HTMLInputElement>(null),
    camera = useRef<HTMLInputElement>(null),
    counter = useRef(0);
  useEffect(() => {
    const ctrl = new AbortController();
    void fetch("/api/auth/me", { signal: ctrl.signal })
      .then((r) => (r.ok ? r.json() : null))
      .then((v) => {
        if (!ctrl.signal.aborted && (v?.ocr === "local" || v?.ocr === "cloud")) engine(v.ocr);
      })
      .catch(() => {});
    return () => {
      ctrl.abort();
      counter.current = 0;
    };
  }, []);
  useEffect(() => {
    if (ticket?.photo) return () => URL.revokeObjectURL(ticket.url);
  }, [ticket]);
  async function read(photo?: File) {
    if (!photo || disabled) return;
    const n = ++counter.current;
    fail("");
    if (
      !["image/jpeg", "image/webp", "image/png"].includes(photo.type) ||
      photo.size > 10 * 1024 * 1024 ||
      !photo.size
    ) {
      fail(t("badFile"));
      return;
    }
    setLoading(true);
    try {
      const small = await preview(photo);
      if (n === counter.current) update({ photo, url: URL.createObjectURL(small) });
    } catch {
      if (n === counter.current) fail(t("badFile"));
    } finally {
      if (n === counter.current) setLoading(false);
    }
  }
  async function scan() {
    if (!ticket?.photo || disabled || ocr === "off") return;
    setLoading(true);
    fail("");
    try {
      const r = await uploadPhoto(tripId, account, ticket.photo, true);
      update(r.ticket, r.reading ?? undefined);
      if (!r.reading) fail(legacy("expense.scanFailed"));
    } catch (e) {
      fail(serverError(e, "expense.scanFailed"));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    function paste(e: ClipboardEvent) {
      if (view || document.querySelector("dialog[open]:not(.entry-shell)")) return;
      const f = e.clipboardData?.files[0];
      if (f) {
        e.preventDefault();
        void read(f);
      }
    }
    window.addEventListener("paste", paste);
    return () => window.removeEventListener("paste", paste);
  });
  const choose = (e: React.ChangeEvent<HTMLInputElement>) => {
    const f = e.currentTarget.files?.[0];
    e.currentTarget.value = "";
    void read(f);
  };
  return (
    <section className="ticket-edit" id="receipt" tabIndex={-1}>
      <div className="section-title">
        <h3>
          <Paperclip />
          {t("receipt")}
        </h3>
        {ticket?.photo && ocr !== "off" && (
          <button className="link" onClick={scan} disabled={disabled}>
            {legacy("expense.scan")}
          </button>
        )}
      </div>
      <input
        type="file"
        hidden
        ref={picker}
        accept="image/jpeg,image/png,image/webp"
        onChange={choose}
        aria-label={t("photo")}
      />
      <input
        type="file"
        hidden
        ref={camera}
        accept="image/jpeg,image/png,image/webp"
        capture="environment"
        onChange={choose}
        aria-label={t("camera")}
      />
      <div
        className={"attach-area" + (over ? " over" : "") + (ticket ? " attached" : "")}
        onDragOver={(e) => {
          e.preventDefault();
          hover(true);
        }}
        onDragLeave={(e) => {
          if (!(e.relatedTarget instanceof Node) || !e.currentTarget.contains(e.relatedTarget))
            hover(false);
        }}
        onDrop={(e) => {
          e.preventDefault();
          hover(false);
          void read(e.dataTransfer.files[0]);
        }}
      >
        {loading ? (
          <p role="status">{t("loadingImage")}</p>
        ) : ticket ? (
          <>
            <button className="file-preview" onClick={() => look(true)}>
              <Thumb ticket={ticket}>
                <Expand />
              </Thumb>
              <span className="grow">
                <strong>{ticket.photo?.name || t("photoLabel")}</strong>
                <small>{t("openReceipt")}</small>
              </span>
            </button>
            <button
              className="icon-only"
              aria-label={t("change")}
              title={t("change")}
              disabled={disabled}
              onClick={() => picker.current?.click()}
            >
              <RefreshCcw />
            </button>
            <button
              className="icon-only danger"
              aria-label={t("remove")}
              title={t("remove")}
              disabled={disabled}
              onClick={() => {
                counter.current++;
                fail("");
                update();
              }}
            >
              <Trash2 />
            </button>
          </>
        ) : (
          <>
            <button
              className="drop-pick"
              disabled={disabled}
              onClick={() => picker.current?.click()}
            >
              <ImagePlus />
              <span>
                <b className="for-wide">{t("promptReceipt")}</b>
                <b className="for-small">{t("photo")}</b>
                <small>JPG, PNG, WebP · 10 MB</small>
              </span>
            </button>
            <button className="capture" disabled={disabled} onClick={() => camera.current?.click()}>
              <Camera size={19} />
              {t("camera")}
            </button>
          </>
        )}
      </div>
      {error && (
        <p role="alert" className="hint alert">
          {error}
        </p>
      )}
      {ticket && mismatch && <p className="hint alert">{t("mismatch")}</p>}
      {ticket?.photo && ocr === "cloud" && (
        <p className="hint alert">{legacy("expense.scanLeaves")}</p>
      )}
      <small className="hint">
        {ticket?.photo && ocr !== "off"
          ? t("ocrChoice")
          : ticket?.file
            ? t("groupPhoto")
            : t("photoOnSave")}
      </small>
      {view && ticket && <Viewer ticket={ticket} close={() => look(false)} />}
    </section>
  );
}
export function ChooseExpense() {
  const { t, money, day } = useLocale();
  const { g, canEdit, edit, pop } = usePanel();
  const options = ordered(g.items.filter((x) => canEdit(x) && !x.ticket));
  return (
    <Modal title={t("attachTo")} close={() => pop(null)}>
      <div className="choice-list">
        <button onClick={() => edit(undefined, "receipt")}>
          <span className="badge mint">
            <Plus />
          </span>
          <b>{t("newExpense")}</b>
          <Next />
        </button>
        {options.map((x) => (
          <button key={x.id} onClick={() => edit(x, "receipt")}>
            <Badge cat={x.cat} />
            <span className="grow">
              <b>{x.description}</b>
              <small>{day(x.day)}</small>
            </span>
            <strong className="num">{money(x.price, x.currency)}</strong>
            <Next />
          </button>
        ))}
      </div>
    </Modal>
  );
}
export function Receipts() {
  const { g, pop, inspect, canEdit, edit } = usePanel(),
    { t, money, day } = useLocale();
  const list = ordered(g.items);
  const attached = list.filter((x) => x.ticket),
    rest = list.filter((x) => !x.ticket);
  return (
    <section className="card vault">
      <div className="vault-top">
        <div>
          <h2>{t("receipts")}</h2>
          <p className="hint">{t("receiptSummary", { n: attached.length, count: list.length })}</p>
        </div>
        <div className="coverage">
          <span>{t("receiptTotal")}</span>
          <strong className="num">{money(attached.reduce((s, x) => s + x.base, 0))}</strong>
        </div>
      </div>
      {attached.length ? (
        <div className="shelf">
          {attached.map((x) => (
            <div className="folder" key={x.id}>
              <button
                className={"tabletop " + x.cat}
                onClick={() => pop({ type: "ticket", ticket: x.ticket!, item: x })}
              >
                <span className="sr-only">{t("openReceipt") + " · " + x.description}</span>
                <span className="paper-art" aria-hidden="true">
                  <Picture key={x.ticket!.url} ticket={x.ticket!} />
                </span>
                <span className="expand">
                  <Expand />
                </span>
              </button>
              <button className="shelf-row" onClick={() => inspect(x)}>
                <span className="grow">
                  <strong>{x.description}</strong>
                  <small>
                    {day(x.day)} · {money(x.price, x.currency)}
                  </small>
                </span>
                <Next />
              </button>
            </div>
          ))}
        </div>
      ) : (
        <div className="empty">
          <PhotoIcon />
          {t("noReceipts")}
        </div>
      )}
      {rest.length ? (
        <>
          <h3 className="without">{t("noReceipt")}</h3>
          <div className="unfiled">
            {rest.map((x) => (
              <div className="missing-ticket" key={x.id}>
                <button className="grow" onClick={() => inspect(x)}>
                  <Badge cat={x.cat} />
                  <span className="grow">
                    <strong>{x.description}</strong>
                    <small>
                      {day(x.day)} · {money(x.price, x.currency)}
                    </small>
                  </span>
                </button>
                {canEdit(x) && (
                  <button className="link" onClick={() => edit(x, "receipt")}>
                    <Paperclip size={16} />
                    {t("attach")}
                  </button>
                )}
              </div>
            ))}
          </div>
        </>
      ) : list.length ? (
        <p className="hint complete">
          <Check size={16} />
          <ReceiptText size={16} />
          {t("receiptSummary", { n: list.length, count: list.length })}
        </p>
      ) : null}
    </section>
  );
}
