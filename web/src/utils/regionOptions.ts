/**
 * 国家/地区选项数据。
 *
 * 代码集合是 ISO 3166-1 alpha-2 的 249 个官方分配代码（含 AQ 南极洲）。
 * 展示名不维护翻译表，而是用 `Intl.DisplayNames(locale, { type: 'region' })`
 * 按当前语言生成（zh-CN / en-US）。
 *
 * 后端 `profiles.region` 仍是 text：这里只做前端规范化，可识别的两位代码
 * 统一存大写代码（CN / AQ），历史自由文本原样保留。
 */

export const ISO_REGION_CODES = [
  'AD', 'AE', 'AF', 'AG', 'AI', 'AL', 'AM', 'AO', 'AQ', 'AR', 'AS', 'AT', 'AU', 'AW', 'AX', 'AZ',
  'BA', 'BB', 'BD', 'BE', 'BF', 'BG', 'BH', 'BI', 'BJ', 'BL', 'BM', 'BN', 'BO', 'BQ', 'BR', 'BS',
  'BT', 'BV', 'BW', 'BY', 'BZ',
  'CA', 'CC', 'CD', 'CF', 'CG', 'CH', 'CI', 'CK', 'CL', 'CM', 'CN', 'CO', 'CR', 'CU', 'CV', 'CW',
  'CX', 'CY', 'CZ',
  'DE', 'DJ', 'DK', 'DM', 'DO', 'DZ',
  'EC', 'EE', 'EG', 'EH', 'ER', 'ES', 'ET',
  'FI', 'FJ', 'FK', 'FM', 'FO', 'FR',
  'GA', 'GB', 'GD', 'GE', 'GF', 'GG', 'GH', 'GI', 'GL', 'GM', 'GN', 'GP', 'GQ', 'GR', 'GS', 'GT',
  'GU', 'GW', 'GY',
  'HK', 'HM', 'HN', 'HR', 'HT', 'HU',
  'ID', 'IE', 'IL', 'IM', 'IN', 'IO', 'IQ', 'IR', 'IS', 'IT',
  'JE', 'JM', 'JO', 'JP',
  'KE', 'KG', 'KH', 'KI', 'KM', 'KN', 'KP', 'KR', 'KW', 'KY', 'KZ',
  'LA', 'LB', 'LC', 'LI', 'LK', 'LR', 'LS', 'LT', 'LU', 'LV', 'LY',
  'MA', 'MC', 'MD', 'ME', 'MF', 'MG', 'MH', 'MK', 'ML', 'MM', 'MN', 'MO', 'MP', 'MQ', 'MR', 'MS',
  'MT', 'MU', 'MV', 'MW', 'MX', 'MY', 'MZ',
  'NA', 'NC', 'NE', 'NF', 'NG', 'NI', 'NL', 'NO', 'NP', 'NR', 'NU', 'NZ',
  'OM',
  'PA', 'PE', 'PF', 'PG', 'PH', 'PK', 'PL', 'PM', 'PN', 'PR', 'PS', 'PT', 'PW', 'PY',
  'QA',
  'RE', 'RO', 'RS', 'RU', 'RW',
  'SA', 'SB', 'SC', 'SD', 'SE', 'SG', 'SH', 'SI', 'SJ', 'SK', 'SL', 'SM', 'SN', 'SO', 'SR', 'SS',
  'ST', 'SV', 'SX', 'SY', 'SZ',
  'TC', 'TD', 'TF', 'TG', 'TH', 'TJ', 'TK', 'TL', 'TM', 'TN', 'TO', 'TR', 'TT', 'TV', 'TW', 'TZ',
  'UA', 'UG', 'UM', 'US', 'UY', 'UZ',
  'VA', 'VC', 'VE', 'VG', 'VI', 'VN', 'VU',
  'WF', 'WS',
  'YE', 'YT',
  'ZA', 'ZM', 'ZW',
] as const;

export type RegionCode = (typeof ISO_REGION_CODES)[number];

const REGION_CODE_SET = new Set<string>(ISO_REGION_CODES);

/*
 * 港澳的展示名显式覆盖 CLDR 45+ 的 `Intl.DisplayNames`：
 * zh-CN 会返回「中国香港特别行政区 / 中国澳门特别行政区」，
 * en-US 会返回「Hong Kong SAR China / Macao SAR China」，都过长且与产品文案不符。
 * 保存值仍然是 ISO 代码，展示与保存保持一一对应。
 */
const REGION_DISPLAY_OVERRIDES: Record<string, Record<'zh-CN' | 'en-US', string>> = {
  HK: { 'zh-CN': '中国香港', 'en-US': 'Hong Kong SAR' },
  MO: { 'zh-CN': '中国澳门', 'en-US': 'Macao SAR' },
};

/*
 * 旧版本把地区当自由文本保存，历史数据里可能出现这些写法。
 * 在读取/保存前归一化成 ISO 代码，避免「显示中国香港特别行政区、保存自由文本」
 * 的不一致；只有明确可识别的地区名才映射，其他自由文本仍然原样保留。
 */
const LEGACY_REGION_ALIASES: Record<string, RegionCode> = {
  '中国香港特别行政区': 'HK',
  '中国香港': 'HK',
  '香港': 'HK',
  'hong kong sar china': 'HK',
  'hong kong sar': 'HK',
  'hong kong': 'HK',
  '中国澳门特别行政区': 'MO',
  '中国澳门': 'MO',
  '澳门': 'MO',
  'macao sar china': 'MO',
  'macao sar': 'MO',
  'macau': 'MO',
  'macao': 'MO',
};

function overrideLocale(locale: string): 'zh-CN' | 'en-US' | null {
  const normalized = locale.toLowerCase();
  if (normalized.startsWith('zh')) {
    return 'zh-CN';
  }
  if (normalized.startsWith('en')) {
    return 'en-US';
  }
  return null;
}

export function isRegionCode(value: string): boolean {
  return REGION_CODE_SET.has(value.trim().toUpperCase());
}

/** 可识别的两位代码规范化为大写，旧版地区名映射成代码；其他历史自由文本原样返回。 */
export function normalizeRegionValue(value?: string | null): string {
  const trimmed = value?.trim() ?? '';
  if (!trimmed) {
    return '';
  }
  const upper = trimmed.toUpperCase();
  if (REGION_CODE_SET.has(upper)) {
    return upper;
  }
  return LEGACY_REGION_ALIASES[trimmed.toLowerCase()] ?? trimmed;
}

type DisplayNamesLike = { of: (regionCode: string) => string | undefined };

const displayNamesCache = new Map<string, DisplayNamesLike | null>();

function displayNamesFor(locale: string): DisplayNamesLike | null {
  const cached = displayNamesCache.get(locale);
  if (cached !== undefined) {
    return cached;
  }
  try {
    const names = new Intl.DisplayNames([locale], { type: 'region' });
    displayNamesCache.set(locale, names);
    return names;
  } catch {
    displayNamesCache.set(locale, null);
    return null;
  }
}

/**
 * 代码按当前语言展示；历史自由文本（非 ISO 代码）原样返回。
 * Intl.DisplayNames 不可用时退化为代码本身。
 */
export function regionDisplayName(codeOrText?: string | null, locale = 'zh-CN'): string {
  const value = codeOrText?.trim() ?? '';
  if (!value) {
    return '';
  }
  const normalized = normalizeRegionValue(value);
  const upper = normalized.toUpperCase();
  if (!REGION_CODE_SET.has(upper)) {
    return value;
  }
  const override = REGION_DISPLAY_OVERRIDES[upper]?.[overrideLocale(locale) ?? 'zh-CN'];
  if (override) {
    return override;
  }
  const localized = displayNamesFor(locale)?.of(upper);
  return localized && localized !== upper ? localized : upper;
}

export type RegionOption = {
  code: RegionCode;
  label: string;
  /** 小写后的「代码 + 中文名 + 英文名」，用于中/英/代码搜索。 */
  search: string;
};

const regionOptionsCache = new Map<string, RegionOption[]>();

/** 全量选项按当前语言排序；搜索索引始终同时包含中文名和英文名。 */
export function regionOptions(locale: string): RegionOption[] {
  const cached = regionOptionsCache.get(locale);
  if (cached) {
    return cached;
  }
  const collator = new Intl.Collator(locale, { sensitivity: 'base' });
  const options = ISO_REGION_CODES.map((code) => {
    const label = regionDisplayName(code, locale);
    const search = `${code} ${regionDisplayName(code, 'zh-CN')} ${regionDisplayName(code, 'en-US')}`.toLowerCase();
    return { code, label, search };
  }).sort((left, right) => collator.compare(left.label, right.label));
  regionOptionsCache.set(locale, options);
  return options;
}

export function filterRegionOptions(options: RegionOption[], query: string): RegionOption[] {
  const needle = query.trim().toLowerCase();
  if (!needle) {
    return options;
  }
  return options.filter((option) => option.search.includes(needle));
}
