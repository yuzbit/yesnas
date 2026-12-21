import { createStore } from './store'

type Option = { id: string; label: string; hint?: string; disabled?: boolean }
type ConfirmRequest = {
  title: string
  desc?: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
  /** a third choice, next to OK; choosing it gives ['other'] */
  otherText?: string
  /** text that must be typed to confirm (for irreversible actions like delete) */
  requireText?: string
  /** affected items, one per line: name and a note on the right (such as size) */
  items?: { note?: string; name: string; sub?: string; meta?: string }[]
  /** items as separate rows with meta in a small tag, such as ports */
  tags?: boolean
  /** a warning icon before the title and this note in a yellow bar under the items */
  warn?: string
  /** a dim last line under items, such as how many more were left out */
  more?: string
  /** a block of code, such as what changed in a file: lines starting with + were added, - removed */
  code?: string
  /** extra checkboxes, all unchecked by default */
  options?: Option[]
  resolve: (ok: boolean, picked: string[]) => void
}

export const confirmState = createStore<ConfirmRequest | null>(null)

/** Unified confirm dialog: await confirm({...}) gives true / false */
export function confirm(req: Omit<ConfirmRequest, 'resolve'>) {
  return new Promise<boolean>((resolve) => confirmState.set({ ...req, resolve }))
}

/** Confirm with checkboxes: gives the checked ids, null on cancel */
export function choose(req: Omit<ConfirmRequest, 'resolve'>) {
  return new Promise<string[] | null>((resolve) => confirmState.set({ ...req, resolve: (ok, picked) => resolve(ok ? picked : null) }))
}

type PromptRequest = {
  title: string
  desc?: string
  label: string
  value?: string
  placeholder?: string
  confirmText?: string
  /** return an error message; an empty string means it passes */
  validate?: (v: string) => string
  resolve: (v: string | null) => void
}

export const promptState = createStore<PromptRequest | null>(null)

/** Unified input dialog: await prompt({...}) gives the input value, null on cancel */
export function prompt(req: Omit<PromptRequest, 'resolve'>) {
  return new Promise<string | null>((resolve) => promptState.set({ ...req, resolve }))
}
