import {savedLanguage,saveLanguage} from './language-storage'

export const language = savedLanguage() === 'uk' ? 'uk' : 'en'
export const t = (en:string, uk:string) => language === 'uk' ? uk : en

export function localized(value?:Partial<Record<'en'|'uk',string>>) {
  return value?.[language] || value?.en || value?.uk || ''
}

export function setLanguage(value:string) {
  saveLanguage(value)
  location.reload()
}
