import { fold } from "./BulkDelete";
import { Icon } from "./ui";

/** Giữ lại các mục có đủ mọi từ đã gõ, không phân biệt dấu và hoa thường. text là mọi chữ của mục mà ô tìm dò tới. */
export function matching<T>(items: T[], query: string, text: (item: T) => string) {
  const words = fold(query).split(/\s+/).filter(Boolean);
  if (words.length === 0) return items;
  return items.filter((item) => {
    const haystack = fold(text(item));
    return words.every((w) => haystack.includes(w));
  });
}

/** Ô tìm trên đầu một danh sách, kèm số mục đang khớp. Chỉ hiện khi danh sách có từ hai mục. */
export function ListSearch(props: { query: string; onChange: (q: string) => void; shown: number; total: number; label: string; hint: string }) {
  if (props.total < 2) return null;
  return (
    <div className="list-tools">
      <label className="search">
        <span className="sr-only">{props.label}</span>
        <Icon name="search" size={16} />
        <input type="search" value={props.query} onChange={(e) => props.onChange(e.target.value)} placeholder={props.label} title={props.hint} />
      </label>
      <span className="muted small" role="status">
        {props.query.trim() ? `${props.shown} / ${props.total}` : `${props.total} mục`}
      </span>
    </div>
  );
}
