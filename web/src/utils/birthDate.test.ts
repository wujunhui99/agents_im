import { describe, expect, it } from 'vitest';
import {
  formatBirthDateForDisplay,
  formatBirthDateInput,
  normalizeBirthDateText,
  validateBirthDate,
} from './birthDate';

describe('validateBirthDate', () => {
  it('accepts slash and dash separators and normalizes to YYYY-MM-DD', () => {
    expect(validateBirthDate('2020/01/02')).toEqual({ ok: true, value: '2020-01-02' });
    expect(validateBirthDate('2020-01-02')).toEqual({ ok: true, value: '2020-01-02' });
    expect(validateBirthDate(' 2020/1/2 ')).toEqual({ ok: true, value: '2020-01-02' });
  });

  it('accepts real leap days and rejects impossible dates', () => {
    expect(validateBirthDate('2020/02/29')).toEqual({ ok: true, value: '2020-02-29' });
    expect(validateBirthDate('2021/02/29')).toEqual({ ok: false, reason: 'invalidDate' });
    expect(validateBirthDate('2020/02/30')).toEqual({ ok: false, reason: 'invalidDate' });
    expect(validateBirthDate('2020/13/01')).toEqual({ ok: false, reason: 'invalidDate' });
    expect(validateBirthDate('2020/00/10')).toEqual({ ok: false, reason: 'invalidDate' });
    expect(validateBirthDate('2020/04/31')).toEqual({ ok: false, reason: 'invalidDate' });
    expect(validateBirthDate('0000/01/01')).toEqual({ ok: false, reason: 'invalidDate' });
  });

  it('rejects values that are not yyyy/mm/dd or yyyy-mm-dd', () => {
    expect(validateBirthDate('2020.01.02')).toEqual({ ok: false, reason: 'format' });
    expect(validateBirthDate('20200102')).toEqual({ ok: false, reason: 'format' });
    expect(validateBirthDate('2020/01')).toEqual({ ok: false, reason: 'format' });
    expect(validateBirthDate('not-a-date')).toEqual({ ok: false, reason: 'format' });
  });

  it('treats an empty value as clearing the birthday', () => {
    expect(validateBirthDate('')).toEqual({ ok: true, value: '' });
    expect(validateBirthDate('   ')).toEqual({ ok: true, value: '' });
  });

  it('rejects future dates by default but allows configuring the limit', () => {
    const now = new Date(2026, 11, 5);
    expect(validateBirthDate('2026/12/06', { now })).toEqual({ ok: false, reason: 'future' });
    expect(validateBirthDate('2026/12/05', { now })).toEqual({ ok: true, value: '2026-12-05' });
    expect(validateBirthDate('2030/01/01', { now, disallowFuture: false })).toEqual({
      ok: true,
      value: '2030-01-01',
    });
  });
});

describe('formatBirthDateForDisplay', () => {
  it('formats the backend YYYY-MM-DD value as yyyy/mm/dd', () => {
    expect(formatBirthDateForDisplay('1996-05-02')).toBe('1996/05/02');
    expect(formatBirthDateForDisplay('2020-01-02')).toBe('2020/01/02');
    expect(formatBirthDateForDisplay('2020/1/2')).toBe('2020/01/02');
  });

  it('keeps empty and unrecognized historical values intact', () => {
    expect(formatBirthDateForDisplay('')).toBe('');
    expect(formatBirthDateForDisplay(undefined)).toBe('');
    expect(formatBirthDateForDisplay('1996')).toBe('1996');
  });
});

describe('normalizeBirthDateText', () => {
  it('normalizes valid input to the display format', () => {
    expect(normalizeBirthDateText('2020-01-02')).toBe('2020/01/02');
    expect(normalizeBirthDateText(' 2020/1/2 ')).toBe('2020/01/02');
  });

  it('leaves invalid input untouched so the user can keep editing', () => {
    expect(normalizeBirthDateText('2020/02/30')).toBe('2020/02/30');
    expect(normalizeBirthDateText('20')).toBe('20');
  });
});

describe('formatBirthDateInput', () => {
  it('adds a slash automatically after a 4-digit year', () => {
    expect(formatBirthDateInput('1999')).toEqual({ value: '1999/', caret: 5 });
    expect(formatBirthDateInput('1999', { previousValue: '199', inputType: 'insertText' })).toEqual({
      value: '1999/',
      caret: 5,
    });
  });

  it('adds a slash after a 2-digit month', () => {
    expect(formatBirthDateInput('199911')).toEqual({ value: '1999/11/', caret: 8 });
    expect(formatBirthDateInput('1999/11')).toEqual({ value: '1999/11/', caret: 8 });
  });

  it('keeps the day as 1 or 2 digits without a trailing slash', () => {
    expect(formatBirthDateInput('1999112').value).toBe('1999/11/2');
    expect(formatBirthDateInput('19991102').value).toBe('1999/11/02');
  });

  it('re-segments pasted dates in dash, slash and compact forms', () => {
    expect(formatBirthDateInput('1999-11-2').value).toBe('1999/11/2');
    expect(formatBirthDateInput('1999/11/02').value).toBe('1999/11/02');
    expect(formatBirthDateInput('19991102').value).toBe('1999/11/02');
  });

  it('does not re-add a slash that the user just deleted', () => {
    expect(
      formatBirthDateInput('1999', { previousValue: '1999/', inputType: 'deleteContentBackward' }),
    ).toEqual({ value: '1999', caret: 4 });
    expect(
      formatBirthDateInput('1999/11', { previousValue: '1999/11/', inputType: 'deleteContentBackward' }),
    ).toEqual({ value: '1999/11', caret: 7 });
  });

  it('deletes digits normally instead of getting stuck', () => {
    expect(
      formatBirthDateInput('1999/1', { previousValue: '1999/11', inputType: 'deleteContentBackward' }).value,
    ).toBe('1999/1');
    expect(
      formatBirthDateInput('199', { previousValue: '1999', inputType: 'deleteContentBackward' }).value,
    ).toBe('199');
  });

  it('restores the caret when editing in the middle', () => {
    const result = formatBirthDateInput('19991', { previousValue: '1999/', caret: 4 });
    expect(result.value).toBe('1999/1');
    expect(result.caret).toBe(4);
  });

  it('keeps the formatted value valid for the backend contract', () => {
    expect(validateBirthDate(formatBirthDateInput('1999112').value)).toEqual({
      ok: true,
      value: '1999-11-02',
    });
  });
});
