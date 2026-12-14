import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import mark from '../brand/hortix-mark.svg';
import markLight from '../brand/hortix-mark-light.svg';
import { Mark } from './mark.tsx';

describe('Mark', () => {
  it('swaps the mark to its light variant in light mode', () => {
    const { container } = render(<Mark size={32} />);
    const imgs = [...container.querySelectorAll('img')];
    expect(imgs).toHaveLength(2);
    const [light, dark] = imgs;
    // Shown without the dark class (light mode), hidden under it, and the other way round.
    expect(light).toHaveAttribute('src', markLight);
    expect(light).toHaveClass('dark:hidden');
    expect(light).not.toHaveClass('hidden');
    expect(dark).toHaveAttribute('src', mark);
    expect(dark).toHaveClass('hidden', 'dark:block');
    expect(markLight).not.toBe(mark);
    for (const img of imgs) {
      expect(img).toHaveAttribute('alt', '');
      expect(img).toHaveAttribute('width', '32');
    }
  });
});
