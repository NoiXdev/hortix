import { beforeEach, describe, expect, it, vi } from 'vitest';
import { APPEARANCE_PREFIX, startAppearance, THEMES } from './appearance.ts';

const root = document.documentElement;

describe('startAppearance', () => {
  beforeEach(() => {
    localStorage.clear();
    root.className = '';
    delete root.dataset.brixTheme;
  });

  it('starts dark on the hortix theme with nothing stored', () => {
    startAppearance();
    expect(root.classList.contains('dark')).toBe(true);
    expect(root.dataset.brixTheme).toBe('hortix');
  });

  it('falls back to dark/hortix from garbage or a foreign theme', () => {
    localStorage.setItem('hortix.mode', 'purple');
    localStorage.setItem('hortix.theme', 'kingfisher');
    startAppearance();
    expect(root.classList.contains('dark')).toBe(true);
    expect(root.dataset.brixTheme).toBe('hortix');
  });

  it('starts dark on the hortix theme when storage is blocked', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError');
    });
    startAppearance();
    expect(root.classList.contains('dark')).toBe(true);
    expect(root.dataset.brixTheme).toBe('hortix');
  });

  it('honours a stored light mode', () => {
    localStorage.setItem('hortix.mode', 'light');
    startAppearance();
    expect(root.classList.contains('dark')).toBe(false);
    expect(root.dataset.brixTheme).toBe('hortix');
  });

  it('keeps its choices under the hortix prefix', () => {
    expect(APPEARANCE_PREFIX).toBe('hortix');
    expect(THEMES).toEqual(['hortix']);
  });
});
