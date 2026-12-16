import {language,t} from './language'

export type TimedMetrics={play_minutes?:number;timed_sessions?:number}

export function reportedMinutes({play_minutes,timed_sessions}:TimedMetrics):number|undefined{
  return typeof timed_sessions==='number'&&Number.isSafeInteger(timed_sessions)&&timed_sessions>0&&
    typeof play_minutes==='number'&&Number.isSafeInteger(play_minutes)&&play_minutes>=0?play_minutes:undefined
}

export const playTimeLabel=t('Play time','Час гри')
export const noPlayTime=t('No synced play time for this period.','За цей період немає синхронізованого часу гри.')
export const playTimeHelp=t(
  'Only synced sessions from compatible firmware are counted. Play time is grouped by the first successful sync date (UTC), not the date played. Durations use complete minutes. A dash means no synced duration data yet.',
  'Враховуються лише синхронізовані сеанси із сумісних прошивок. Час гри відображається за датою першої успішної синхронізації (UTC), а не датою гри. Враховуються повні хвилини. Риска означає, що ще немає синхронізованих даних про тривалість.')

export function playDuration(minutes:number|undefined){
  if(minutes===undefined)return '—'
  const hours=Math.floor(minutes/60), rest=minutes%60
  const whole=rest.toLocaleString(language)+t('m',' хв')
  return hours?hours.toLocaleString(language)+t('h',' год')+(rest?' '+whole:''):whole
}

export function averageDuration(metrics:TimedMetrics){
  const minutes=reportedMinutes(metrics)
  return playDuration(minutes===undefined?undefined:Math.round(minutes/metrics.timed_sessions!))
}
