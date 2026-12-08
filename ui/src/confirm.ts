import { reactive } from 'vue'

export interface Question {
  title: string
  text: string
  action: string
}

export const question = reactive({
  open: false,
  title: '',
  text: '',
  action: '',
})

let answer: (yes: boolean) => void = () => {}

// Replaces window.confirm with the styled dialog in ConfirmDialog.vue, which
// App.vue mounts once.
export function ask({ title, text, action }: Question): Promise<boolean> {
  answer(false)
  Object.assign(question, { open: true, title, text, action })
  return new Promise((resolve) => (answer = resolve))
}

export function reply(yes: boolean) {
  question.open = false
  answer(yes)
  answer = () => {}
}
