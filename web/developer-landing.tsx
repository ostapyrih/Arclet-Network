import {pageURL} from './site-hosts'
import {AsyncState} from './async-state'
import {useState,type ReactNode} from 'react'
import {DeveloperWorkspaceLabel,studioURL} from './developer-docs'
import {GameTitle} from './game-title'
import {ReleaseChip} from './developer-releases'
import {language,t} from './language'
import {useStoreCatalog} from './store-catalog'
import './developer-landing.css'

export type Project={
  game:string; title:string; description:string; owned:boolean
  review_kind?:'build'|'listing'|null; review_status?:'review'|'approved'|null
}
export function ProjectsLanding({projects,loaded,error,notice,navigation}:{
  projects:Project[];loaded:boolean;error:boolean;notice:ReactNode;navigation:ReactNode
}){
  const [query,search]=useState('')
  const catalog=useStoreCatalog(!!projects.length)
  const needle=query.trim().toLocaleLowerCase(language)
  const visible=projects.filter(p=>[p.title,p.game].some(value=>value.toLocaleLowerCase(language).includes(needle)))
  const count=visible.length.toLocaleString(language)
  const label=t('Find a project','Знайти проєкт')
  return <section className="projects-landing" aria-labelledby="projects-title">
    <header className="projects-heading">
      <div>
        <DeveloperWorkspaceLabel/>
        <h1 id="projects-title">{t('Your projects','Ваші проєкти')}</h1>
        <p>{t('Build and listing status in one place.','Статус збірок і лістингів на одному екрані.')}</p>
      </div>
      <a className="release-action primary" href={pageURL('/developer/new/')}><span aria-hidden="true">＋ </span>{t('New project','Новий проєкт')}</a>
    </header>
    {navigation}
    {notice}
    {!loaded&&!error&&<AsyncState kind="loading">{t('Loading projects…','Завантаження проєктів…')}</AsyncState>}
    {loaded&&!projects.length&&<AsyncState kind="empty" as="div" className="dev-empty"><h2>{t('No projects yet','Проєктів ще немає')}</h2>
      <p>{t('Create a project, upload a private build, and submit it for review when it is ready.','Створіть проєкт, завантажте приватну збірку й подайте її на перевірку, коли вона буде готова.')}</p>
      <a className="release-action" href={studioURL}>{t('Make a game in Arclet Studio','Зробити гру в Arclet Studio')}</a>
    </AsyncState>}
    {!!projects.length&&<div className="release-card projects-list">
      <div className="projects-filters">
        <label><svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4"/><path d="m10 10 3 3"/></svg>
          <input type="search" aria-label={label} placeholder={label} value={query} onChange={e=>search(e.currentTarget.value)}/></label>
        <output>{t('Projects: ','Проєктів: ')}{count}</output>
      </div>
      {!visible.length?<AsyncState kind="empty">{t('No matching projects.','Немає відповідних проєктів.')}</AsyncState>:
      <table className="projects-table" role="table" aria-label={t('Projects','Проєкти')}>
        <thead role="rowgroup"><tr role="row"><th scope="col">{t('Project','Проєкт')}</th>
          <th scope="col">{t('Store version','Версія в магазині')}</th><th scope="col">{t('Status','Стан')}</th>
          <th scope="col" aria-label={t('Actions','Дії')}></th></tr></thead>
        <tbody role="rowgroup">{visible.map(p=>{
          const published=catalog.games?.get(p.game)
          const review=p.owned?p.review_status:undefined
          const kind=p.review_kind
          const state=review==='review'&&kind
            ?{text:kind==='listing'?t('Listing in review','Лістинг на перевірці'):t('Build in review','Збірка на перевірці'),tone:'wait' as const}
            :review==='approved'&&kind
              ?{text:kind==='listing'?t('Listing approved','Лістинг схвалено'):t('Build approved','Збірку схвалено'),tone:'wait' as const}
              :published?{text:t('In Store','У магазині'),tone:'live' as const}
              :{text:catalog.games?t('Not in Store','Не в магазині'):catalog.status==='error'?t('Store unavailable','Магазин недоступний'):t('Checking Store…','Перевіряємо магазин…'),tone:'draft' as const}
          const href=pageURL('/developer/games/'+encodeURIComponent(p.game)+'/')
          return <tr role="row" key={p.game}>
            <td role="cell"><GameTitle className="projects-name" icon={published?.icon_base64}
              initials={{className:'projects-icon',text:p.title.slice(0,2).toLocaleUpperCase(language)}}
              title={<a className="projects-title-link" href={href}>{p.title}</a>}
              meta={<small className="projects-meta">{p.game} · {p.owned?t('Owner','Власник'):t('Tester','Тестувальник')}</small>}/></td>
            <td className="projects-version" role="cell"><span className="projects-version-label">{t('Store','Магазин')} · </span>{published?.version?'v'+published.version:'—'}</td>
            <td role="cell" className="projects-status"><ReleaseChip state={state}/></td>
            <td role="cell" className="projects-open"><a className="release-action" aria-label={t("Open ","Відкрити ")+p.title} href={href}><span className="projects-open-caption">{t('Open','Відкрити')} →</span>
              <span className="projects-open-glyph" aria-hidden="true"><svg viewBox="0 0 16 16" fill="none" stroke="currentColor"
                strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round"><path d="M3 8h10m-4-4 4 4-4 4"/></svg></span>
            </a></td>
          </tr>
        })}</tbody>
      </table>}
    </div>}
  </section>
}
