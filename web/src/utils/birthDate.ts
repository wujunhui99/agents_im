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

/** 生日输入最多 8 位数字：YYYYMMDD。 */
const BIRTH_DATE_MAX_DIGITS = 8;

export type BirthDateInputOptions = {
  /** 上一次渲染的输入值；用于识别「只删掉了分隔符」的 Backspace/Delete。 */
  previousValue?: string;
  /** 原生 InputEvent.inputType（insertText / deleteContentBackward / …）。 */
  inputType?: string;
  /** 变更后的光标位置（selectionStart）。 */
  caret?: number;
};

export type BirthDateInputResult = {
  /** 自动补斜杠后的展示值。 */
  value: string;
  /** 格式化后的光标位置。 */
  caret: number;
};

function digitsOnly(value: string): string {
  return value.replace(/\D/g, '');
}

function countDigitsBefore(value: string, index: number): number {
  let count = 0;
  const end = Math.min(index, value.length);
  for (let i = 0; i < end; i += 1) {
    if (/\d/.test(value[i])) {
      count += 1;
    }
  }
  return count;
}

function caretAfterDigits(value: string, digitCount: number): number {
  if (digitCount <= 0) {
    return 0;
  }
  let seen = 0;
  for (let i = 0; i < value.length; i += 1) {
    if (!/\d/.test(value[i])) {
      continue;
    }
    seen += 1;
    if (seen === digitCount) {
      return i + 1;
    }
  }
  return value.length;
}

/**
 * 按 8 位数字拼出 `yyyy/mm/dd`。
 *
 * - 正好 4 位年份且还在继续输入时补 `yyyy/`；
 * - 正好 6 位（年份 + 两位月份）时补 `yyyy/mm/`；
 * - 日为 1~2 位，不再补尾部分隔符。
 */
function formatBirthDateDigits(digits: string, autoAppendSeparator: boolean): string {
  if (digits.length <= 4) {
    return digits.length === 4 && autoAppendSeparator ? `${digits}/` : digits;
  }
  const year = digits.slice(0, 4);
  const rest = digits.slice(4);
  if (rest.length <= 2) {
    return rest.length === 2 && autoAppendSeparator ? `${year}/${rest}/` : `${year}/${rest}`;
  }
  return `${year}/${rest.slice(0, 2)}/${rest.slice(2)}`;
}

/**
 * 输入过程中的生日格式化：只保留数字，自动补 `/`，并保持光标位置。
 *
 * 关键点：Backspace/Delete 删掉的如果只是自动补出来的分隔符，就原样保留
 * 删除后的值，不再立刻补回 `/`，否则用户会觉得输入框「卡住」。
 * 粘贴 `1999-11-2` / `19991102` 时按数字重新分段。
 */
export function formatBirthDateInput(
  rawValue: string,
  options: BirthDateInputOptions = {},
): BirthDateInputResult {
  const previousValue = options.previousValue ?? '';
  const inputType = options.inputType ?? '';
  const caret = Math.min(Math.max(options.caret ?? rawValue.length, 0), rawValue.length);
  const digits = digitsOnly(rawValue).slice(0, BIRTH_DATE_MAX_DIGITS);
  const previousDigits = digitsOnly(previousValue);

  const separatorDeleted =
    previousValue !== '' &&
    rawValue.length < previousValue.length &&
    digits === previousDigits;

  // 只删掉了分隔符：保留用户当前看到的值，避免自动补回的 `/` 让删除失效。
  if (separatorDeleted) {
    return { value: rawValue, caret };
  }

  // 输入框里把 `1999/` 的 `/` 删掉时上方分支已处理；其余删除不再补尾部分隔符。
  const isDeletion =
    inputType.startsWith('delete') || (inputType === '' && digits.length < previousDigits.length);
  const value = formatBirthDateDigits(digits, !isDeletion);

  // 在末尾输入时光标停在末尾；中间编辑时按「光标前有多少位数字」重新定位。
  const nextCaret = caret >= rawValue.length
    ? value.length
    : caretAfterDigits(value, countDigitsBefore(rawValue, caret));

  return { value, caret: nextCaret };
}
