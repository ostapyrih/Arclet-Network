import {languageStorageKey as storageKey} from './language-storage'

export const language = localStorage.getItem(storageKey) === 'uk' ? 'uk' : 'en'
export const t = (en:string, uk:string) => language === 'uk' ? uk : en

export function localized(value?:Partial<Record<'en'|'uk',string>>) {
  return value?.[language] || value?.en || value?.uk || ''
}

export function setLanguage(value:string) {
  localStorage.setItem(storageKey, value)
  location.reload()
}
