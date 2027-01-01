import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { matching } from "./ListSearch";
import { Icon } from "./ui";

type Option = { id: number; name: string };

/**
 * Ô chọn project có tìm kiếm: bấm vào thì hiện cả danh sách, gõ vài chữ thì danh sách chỉ còn project có tên khớp
 * (không phân biệt dấu và hoa thường). Mũi tên lên xuống để dò, Enter hoặc bấm để chọn, Esc để thôi.
 * Danh sách là một lớp nổi bám theo ô, nên không bị khung chứa (hộp thoại, thanh lọc) cắt mất và không đẩy bố cục.
 */
export function ProjectPicker(props: {
  /** Số của project đang chọn; 0 là không chọn. */
  value: number;
  onChange: (id: number) => void;
  projects: Option[] | null | undefined;
  /** Chữ của lựa chọn "không chọn project" (giá trị 0), ví dụ "Tất cả". Bỏ trống thì không có lựa chọn này. */
  none?: string;
  /** Chữ hiện khi project đang chọn không còn trong danh sách. */
  missing?: string;
  disabled?: boolean;
  title?: string;
  /** Tên của ô cho trình đọc màn hình, dùng khi ô không nằm trong một nhãn có chữ. */
  label?: string;
}) {
  const projects = props.projects ?? [];
  const options: Option[] = props.none === undefined ? projects : [{ id: 0, name: props.none }, ...projects];
  const current = options.find((o) => o.id === props.value);
  const shownName = current ? current.name : props.value !== 0 ? (props.missing ?? "") : "";

  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const [place, setPlace] = useState<CSSProperties>({});
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const listId = useId();

  const found = open ? matching(options, query, (o) => o.name) : [];
  const at = Math.min(active, Math.max(0, found.length - 1));

  function show(startQuery = "") {
    setQuery(startQuery);
    setActive(startQuery === "" ? Math.max(0, options.findIndex((o) => o.id === props.value)) : 0);
    setOpen(true);
  }

  function hide() {
    setOpen(false);
    setQuery("");
  }

  function choose(o: Option) {
    hide();
    if (o.id !== props.value) props.onChange(o.id);
  }

  // Đặt danh sách ngay dưới ô; không đủ chỗ thì lật lên trên. Tính lại khi trang cuộn hoặc đổi cỡ.
  useLayoutEffect(() => {
    if (!open) return;
    const locate = () => {
      const box = input.current?.getBoundingClientRect();
      if (!box) return;
      const below = window.innerHeight - box.bottom - 12;
      const above = box.top - 12;
      const up = below < 160 && above > below;
      setPlace({
        left: Math.max(8, Math.min(box.left, window.innerWidth - box.width - 8)),
        minWidth: box.width,
        maxHeight: Math.max(96, Math.min(300, up ? above : below)),
        ...(up ? { bottom: window.innerHeight - box.top + 4 } : { top: box.bottom + 4 }),
      });
    };
    locate();
    window.addEventListener("scroll", locate, true);
    window.addEventListener("resize", locate);
    return () => {
      window.removeEventListener("scroll", locate, true);
      window.removeEventListener("resize", locate);
    };
  }, [open]);

  // Mục đang dò luôn nằm trong phần nhìn thấy của danh sách.
  useEffect(() => {
    if (!open) return;
    const box = list.current;
    const row = box?.children[at] as HTMLElement | undefined;
    if (!box || !row) return;
    if (row.offsetTop < box.scrollTop) box.scrollTop = row.offsetTop;
    else if (row.offsetTop + row.offsetHeight > box.scrollTop + box.clientHeight) box.scrollTop = row.offsetTop + row.offsetHeight - box.clientHeight;
  }, [open, at, query]);

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.nativeEvent.isComposing) return;
    if (!open) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp" || e.key === "Enter") {
        e.preventDefault();
        show();
      } else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
        // Gõ chữ lúc danh sách đang đóng: mở danh sách với ô trống để chữ vừa gõ thành từ tìm, không nối vào tên đang hiện.
        show();
      }
      return;
    }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (found.length > 0) setActive((at + (e.key === "ArrowDown" ? 1 : found.length - 1)) % found.length);
    } else if (e.key === "Home" && query === "") {
      e.preventDefault();
      setActive(0);
    } else if (e.key === "End" && query === "") {
      e.preventDefault();
      setActive(Math.max(0, found.length - 1));
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (found[at]) choose(found[at]);
    } else if (e.key === "Escape") {
      // Esc chỉ đóng danh sách, không đóng luôn hộp thoại đang chứa ô này.
      e.preventDefault();
      e.stopPropagation();
      hide();
    }
  }

  const longest = options.reduce((n, o) => Math.max(n, o.name.length), shownName.length);
  const width = { "--combo-w": `calc(${Math.min(30, Math.max(9, longest))}ch + 40px)` } as CSSProperties;

  return (
    <span className={`combo${open ? " combo-open" : ""}`} style={width}>
      <input
        ref={input}
        type="text"
        role="combobox"
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={open && found[at] ? `${listId}-${found[at].id}` : undefined}
        aria-label={props.label}
        autoComplete="off"
        spellCheck={false}
        disabled={props.disabled}
        title={props.title}
        value={open ? query : shownName}
        placeholder={open ? shownName || "Gõ để tìm" : "Chọn project"}
        onChange={(e) => {
          if (open) {
            setQuery(e.target.value);
            setActive(0);
          } else {
            show(e.target.value);
          }
        }}
        onFocus={(e) => e.target.select()}
        onClick={() => {
          if (!open) show();
          else if (query === "") hide();
        }}
        onBlur={hide}
        onKeyDown={onKeyDown}
      />
      <Icon name="chevron" size={14} />
      {open && (
        // Bấm trong danh sách không làm ô mất con trỏ; chặn luôn việc nhãn bao ngoài tự bấm lại vào ô.
        <div ref={list} id={listId} className="combo-list" role="listbox" style={place} onMouseDown={(e) => e.preventDefault()} onClick={(e) => e.preventDefault()}>
          {found.map((o, i) => (
            <div
              key={o.id}
              id={`${listId}-${o.id}`}
              role="option"
              aria-selected={o.id === props.value}
              className={`combo-item${i === at ? " combo-at" : ""}${o.id === props.value ? " combo-on" : ""}${o.id === 0 ? " combo-none" : ""}`}
              onMouseMove={() => i !== at && setActive(i)}
              onClick={() => choose(o)}
            >
              {o.name}
            </div>
          ))}
          {found.length === 0 && <div className="combo-empty">Không có project nào khớp.</div>}
        </div>
      )}
    </span>
  );
}
