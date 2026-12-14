import { describe, expect, it } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useForm, type UseFormReturn } from 'react-hook-form';
import { Input } from '@noix-dev/brix-react';
import { bindText } from './formBinding.ts';

type Values = { name: string };

function Harness({ expose, onSubmit }: { expose: (form: UseFormReturn<Values>) => void; onSubmit: (v: Values) => void }) {
  const form = useForm<Values>({ defaultValues: { name: 'start' } });
  expose(form);
  return (
    <form onSubmit={form.handleSubmit(onSubmit)}>
      <Input aria-label="Name" {...bindText(form, 'name', { required: 'Required.' })} />
      <button type="submit">Save</button>
    </form>
  );
}

describe('bindText', () => {
  it('shows the default value, submits what was typed and follows reset and setValue', async () => {
    let form!: UseFormReturn<Values>;
    let submitted: Values | undefined;
    render(<Harness expose={(f) => (form = f)} onSubmit={(v) => (submitted = v)} />);
    const input = screen.getByLabelText('Name');
    expect(input).toHaveValue('start');

    await userEvent.clear(input);
    await userEvent.type(input, 'typed');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(submitted).toEqual({ name: 'typed' });

    act(() => form.reset({ name: '' }));
    expect(input).toHaveValue('');
    act(() => form.setValue('name', 'set'));
    expect(input).toHaveValue('set');
  });

  it('lets the form focus a failed field through the ref', async () => {
    render(<Harness expose={() => {}} onSubmit={() => {}} />);
    const input = screen.getByLabelText('Name');
    await userEvent.clear(input);
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(input).toHaveFocus();
  });
});
