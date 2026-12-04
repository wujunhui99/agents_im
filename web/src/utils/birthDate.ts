/**
 * 生日输入的解析与格式化。
 *
 * 后端契约固定为 `YYYY-MM-DD`。UI 不使用 `<input type="date">`（浏览器会按
 * locale 渲染成 `年/月/日` 等无法控制的格式），改为文本输入并统一展示为
 * `yyyy/mm/dd`，同时接受 `2020/01/02` 与 `2020-01-02` 两种写法。
 */

export type BirthDateErrorReason = 'format' | 'invalidDate' | 'future';

export type BirthDateValidationOptions = {
  /** 是否拒绝未来日期，默认 true。 */
  disallowFuture?: boolean;
  /** 判断「今天」的参考时间，默认当前时间；测试可注入固定值。 */
  now?: Date;
};

export type BirthDateValidationResult =
  | { ok: true; value: string }
  | { ok: false; reason: BirthDateErrorReason };

const BIRTH_DATE_PATTERN = /^(\d{4})[/-](\d{1,2})[/-](\d{1,2})$/;

type DateParts = { year: number; month: number; day: number };

function pad2(value: number) {
  return String(value).padStart(2, '0');
}

function matchBirthDate(input: string): DateParts | null {
  const match = BIRTH_DATE_PATTERN.exec(input.trim());
  if (!match) {
    return null;
  }
  return { year: Number(match[1]), month: Number(match[2]), day: Number(match[3]) };
}

// 用 UTC setter 校验年月日，避免 Date 把 2020/02/30 静默滚到 3 月。
function isRealDate({ year, month, day }: DateParts) {
  if (year < 1 || month < 1 || month > 12 || day < 1 || day > 31) {
    return false;
  }
  const date = new Date(0);
  date.setUTCHours(0, 0, 0, 0);
  date.setUTCFullYear(year, month - 1, day);
  return date.getUTCFullYear() === year && date.getUTCMonth() === month - 1 && date.getUTCDate() === day;
}

function toISODate({ year, month, day }: DateParts) {
  return `${String(year).padStart(4, '0')}-${pad2(month)}-${pad2(day)}`;
}

function localTodayISO(now: Date) {
  return `${String(now.getFullYear()).padStart(4, '0')}-${pad2(now.getMonth() + 1)}-${pad2(now.getDate())}`;
}

/**
 * 校验生日输入并归一化为后端使用的 `YYYY-MM-DD`。
 * 空值代表清空/未设置，校验通过并返回空字符串。
 */
export function validateBirthDate(input: string, options: BirthDateValidationOptions = {}): BirthDateValidationResult {
  const trimmed = input.trim();
  if (!trimmed) {
    return { ok: true, value: '' };
  }

  const parts = matchBirthDate(trimmed);
  if (!parts) {
    return { ok: false, reason: 'format' };
  }
  if (!isRealDate(parts)) {
    return { ok: false, reason: 'invalidDate' };
  }

  const iso = toISODate(parts);
  if ((options.disallowFuture ?? true) && iso > localTodayISO(options.now ?? new Date())) {
    return { ok: false, reason: 'future' };
  }
  return { ok: true, value: iso };
}

/**
 * 把后端返回的 `YYYY-MM-DD`（或任意合法写法）格式化为展示用的 `yyyy/mm/dd`。
 * 无法识别的历史值原样返回，避免丢数据。
 */
export function formatBirthDateForDisplay(value?: string | null): string {
  const trimmed = value?.trim() ?? '';
  if (!trimmed) {
    return '';
  }
  const parts = matchBirthDate(trimmed);
  if (!parts || !isRealDate(parts)) {
    return trimmed;
  }
  return `${String(parts.year).padStart(4, '0')}/${pad2(parts.month)}/${pad2(parts.day)}`;
}

/**
 * 失焦时把合法的输入统一成 `yyyy/mm/dd`；非法输入保持原样，方便用户继续修改。
 */
export function normalizeBirthDateText(input: string): string {
  const trimmed = input.trim();
  const parts = matchBirthDate(trimmed);
  if (!parts || !isRealDate(parts)) {
    return trimmed;
  }
  return `${String(parts.year).padStart(4, '0')}/${pad2(parts.month)}/${pad2(parts.day)}`;
}
