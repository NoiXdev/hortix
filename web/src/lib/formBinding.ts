import type { FieldPath, FieldValues, RegisterOptions, UseFormRegister, UseFormWatch } from 'react-hook-form';

/** The part of a react-hook-form form that bindText needs. */
export interface TextForm<T extends FieldValues> {
  register: UseFormRegister<T>;
  watch: UseFormWatch<T>;
}

/**
 * bindText connects a Brix `Input` or `Textarea` to a react-hook-form field:
 * spread it on the control (`<Input {...field.attrs} {...bindText(form, 'name')} />`).
 *
 * Brix fields are controlled: they always render their own `value`. A bare
 * `register` hands its values to the DOM node (the default values, `reset`,
 * `setValue`), which the field's next render overwrites, so it shows an
 * empty field and drops a reset. This adds the form's value as `value`
 * beside what `register` returns (name, onChange, onBlur and the ref the
 * form focuses a failed field through).
 */
export function bindText<T extends FieldValues, N extends FieldPath<T>>(form: TextForm<T>, name: N, options?: RegisterOptions<T, N>) {
  // watch, not useController: register keeps its own ref, validation and
  // onChange semantics; only the displayed value is added.
  const value: unknown = form.watch(name);
  return { ...form.register(name, options), value: String(value ?? '') };
}
