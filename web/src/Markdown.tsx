import type { ReactNode } from "react";

/** Chữ trong dòng: `mã`, **đậm** và [liên kết](https://…). Liên kết chỉ nhận địa chỉ http, https và mở ở thẻ mới. */
function inline(text: string): ReactNode[] {
  return text.split(/(`[^`\n]+`|\*\*[^*\n]+\*\*|\[[^\]\n]+\]\(https?:\/\/[^\s)]+\))/g).map((part, i) => {
    if (part.length > 2 && part.startsWith("`") && part.endsWith("`")) return <code key={i}>{part.slice(1, -1)}</code>;
    if (part.length > 4 && part.startsWith("**") && part.endsWith("**")) return <strong key={i}>{part.slice(2, -2)}</strong>;
    const link = /^\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)$/.exec(part);
    if (link) {
      return (
        <a key={i} href={link[2]} target="_blank" rel="noreferrer noopener">
          {link[1]}
        </a>
      );
    }
    return part;
  });
}

/** Các ô của một dòng bảng Markdown ("| a | b |"); null nếu dòng không phải dòng bảng. */
function tableCells(line: string): string[] | null {
  const t = line.trim();
  if (!t.startsWith("|") || t.length < 2) return null;
  return t
    .slice(1, t.endsWith("|") ? -1 : undefined)
    .split("|")
    .map((c) => c.trim());
}

/** Dòng ngăn giữa tên cột và dữ liệu của bảng: "|---|:--:|". */
const isTableRule = (cells: string[] | null) => !!cells && cells.length > 0 && cells.every((c) => /^:?-{2,}:?$/.test(c));

/**
 * Hiện lời của agent với phần Markdown hay gặp: khối mã, tiêu đề, danh sách, bảng, trích dẫn, đường kẻ ngang, chữ đậm,
 * mã trong dòng và liên kết. Dùng cho khung chat và phần Trao đổi của task.
 * Mọi thứ đều thành phần tử React, không chèn HTML thô, nên nội dung agent viết không chạy được như mã của trang.
 */
export function Markdown({ text }: { text: string }) {
  const out: ReactNode[] = [];
  const lines = text.replace(/\r/g, "").split("\n");
  let para: string[] = [];
  let quote: string[] = [];
  let list: { ordered: boolean; items: string[] } | null = null;
  const flush = () => {
    if (para.length > 0) {
      out.push(<p key={out.length}>{inline(para.join("\n"))}</p>);
      para = [];
    }
    if (quote.length > 0) {
      out.push(<blockquote key={out.length}>{inline(quote.join("\n"))}</blockquote>);
      quote = [];
    }
    if (list) {
      const items = list.items.map((item, i) => <li key={i}>{inline(item)}</li>);
      out.push(list.ordered ? <ol key={out.length}>{items}</ol> : <ul key={out.length}>{items}</ul>);
      list = null;
    }
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.trimStart().startsWith("```")) {
      flush();
      const code: string[] = [];
      for (i++; i < lines.length && !lines[i].trimStart().startsWith("```"); i++) code.push(lines[i]);
      out.push(
        <pre key={out.length}>
          <code>{code.join("\n")}</code>
        </pre>,
      );
      continue;
    }
    const head = tableCells(line);
    if (head && isTableRule(tableCells(lines[i + 1] ?? ""))) {
      flush();
      const rows: string[][] = [];
      for (i += 2; i < lines.length; i++) {
        const cells = tableCells(lines[i]);
        if (!cells) break;
        rows.push(cells);
      }
      i--; // dòng vừa dừng lại chưa thuộc bảng: để vòng lặp xử lý tiếp
      out.push(
        <div key={out.length} className="chat-md-table">
          <table>
            <thead>
              <tr>
                {head.map((c, n) => (
                  <th key={n}>{inline(c)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((cells, r) => (
                <tr key={r}>
                  {head.map((_, n) => (
                    <td key={n}>{inline(cells[n] ?? "")}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }
    const heading = /^(#{1,4})\s+(.*)$/.exec(line);
    const bullet = /^\s*[-*•]\s+(.*)$/.exec(line);
    const numbered = /^\s*\d+[.)]\s+(.*)$/.exec(line);
    const quoted = /^\s*>\s?(.*)$/.exec(line);
    if (heading) {
      flush();
      // Mọi cấp đều là h4 để không chen vào dàn tiêu đề của trang; cỡ chữ theo cấp của agent viết.
      out.push(
        <h4 key={out.length} className={`chat-md-h${heading[1].length}`}>
          {inline(heading[2])}
        </h4>,
      );
    } else if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) {
      flush();
      out.push(<hr key={out.length} />);
    } else if (quoted) {
      if (para.length > 0 || list) flush();
      quote.push(quoted[1]);
    } else if (bullet || numbered) {
      const ordered = !bullet;
      if (para.length > 0 || quote.length > 0 || (list && list.ordered !== ordered)) flush();
      list ??= { ordered, items: [] };
      list.items.push((bullet ?? numbered)![1]);
    } else if (line.trim() === "") {
      flush();
    } else if (list && /^\s+\S/.test(line)) {
      list.items[list.items.length - 1] += "\n" + line.trim(); // dòng thụt vào nối tiếp mục đang viết
    } else {
      if (list || quote.length > 0) flush();
      para.push(line);
    }
  }
  flush();
  return <div className="chat-md">{out}</div>;
}
