import {useEffect,useState,type ReactNode} from 'react'
import {GameIcon} from './cover'
import {catalogVersion,ReleaseChip} from './developer-releases'
import {language,t} from './language'
import {iconPaths,storeBase} from './store-media'
import './developer-landing.css'

export type Project={
  game:string; title:string; description:string; owned:boolean
  review_kind?:'build'|'listing'|null; review_status?:'review'|'approved'|null
}
type PublicGame={icon?:string; version?:string}
type Catalog=Map<string,PublicGame>|'unavailable'|undefined
type CatalogGame={id?:string;icon_base64?:string;version?:string;kind?:string}

export function ProjectsLanding({projects,loaded,error,notice,navigation}:{
  projects:Project[];loaded:boolean;error:boolean;notice:ReactNode;navigation:ReactNode
}){
  const [query,search]=useState('')
  const [catalog,setCatalog]=useState<Catalog>()
  const needle=query.trim().toLocaleLowerCase(language)
  const visible=projects.filter(p=>[p.title,p.game].some(value=>value.toLocaleLowerCase(language).includes(needle)))
  useEffect(()=>{
    if(!projects.length)return
    const request=new AbortController()
    fetch(storeBase+'catalog.json',{credentials:'omit',cache:'no-cache',signal:request.signal})
      .then(async r=>{
        if(!r.ok)throw Error()
        const data:{games:CatalogGame[]}=await r.json()
        if(!Array.isArray(data.games))throw Error()
        const known=new Map<string,PublicGame>()
        for(const game of data.games)
          if(typeof game?.id==='string'&&game.kind!=='system')
            known.set(game.id,{
              icon:typeof game.icon_base64==='string'&&iconPaths(game.icon_base64)?game.icon_base64:undefined,
              version:catalogVersion(game.version)!==undefined?game.version:undefined
            })
        if(!request.signal.aborted)setCatalog(known)
      }).catch(()=>{if(!request.signal.aborted)setCatalog('unavailable')})
    return ()=>request.abort()
  },[!!projects.length])
  const count=visible.length.toLocaleString(language)
  const label=t('Find a project','Знайти проєкт')
  return <section className="projects-landing" aria-labelledby="projects-title">
    <header className="projects-heading">
      <div>
        <div className="release-workspace">{t('Developer Console','Кабінет розробника')}</div>
        <h1 id="projects-title">{t('Your projects','Ваші проєкти')}</h1>
        <p>{t('Build and listing status in one place.','Статус збірок і лістингів на одному екрані.')}</p>
      </div>
      <a className="release-action primary" href="/developer/new/"><span aria-hidden="true">＋ </span>{t('New project','Новий проєкт')}</a>
    </header>
    {navigation}
    {notice}
    {!loaded&&!error&&<p role="status">{t('Loading projects…','Завантаження проєктів…')}</p>}
    {loaded&&!projects.length&&<div className="dev-empty"><h2>{t('No projects yet','Проєктів ще немає')}</h2>
      <p>{t('Create a project, upload a private build, and submit it for review when it is ready.','Створіть проєкт, завантажте приватну збірку й подайте її на перевірку, коли вона буде готова.')}</p>
    </div>}
    {!!projects.length&&<div className="release-card projects-list">
      <div className="projects-filters">
        <label><svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4"/><path d="m10 10 3 3"/></svg>
          <input type="search" aria-label={label} placeholder={label} value={query} onChange={e=>search(e.currentTarget.value)}/></label>
        <output>{t('Projects: ','Проєктів: ')}{count}</output>
      </div>
      {!visible.length?<p role="status">{t('No matching projects.','Немає відповідних проєктів.')}</p>:
      <table className="projects-table" role="table" aria-label={t('Projects','Проєкти')}>
        <thead role="rowgroup"><tr role="row"><th scope="col">{t('Project','Проєкт')}</th>
          <th scope="col">{t('Store version','Версія в магазині')}</th><th scope="col">{t('Status','Стан')}</th>
          <th scope="col" aria-label={t('Actions','Дії')}></th></tr></thead>
        <tbody role="rowgroup">{visible.map(p=>{
          const published=catalog instanceof Map?catalog.get(p.game):undefined
          const review=p.owned?p.review_status:undefined
          const kind=p.review_kind
          const state=review==='review'&&kind
            ?{text:kind==='listing'?t('Listing in review','Лістинг на перевірці'):t('Build in review','Збірка на перевірці'),tone:'wait' as const}
            :review==='approved'&&kind
              ?{text:kind==='listing'?t('Listing approved','Лістинг схвалено'):t('Build approved','Збірку схвалено'),tone:'wait' as const}
              :published?{text:t('In Store','У магазині'),tone:'live' as const}
              :{text:catalog instanceof Map?t('Not in Store','Не в магазині'):catalog?t('Store unavailable','Магазин недоступний'):t('Checking Store…','Перевіряємо магазин…'),tone:'draft' as const}
          const href='/developer/games/'+encodeURIComponent(p.game)+'/'
          return <tr role="row" key={p.game}>
            <td role="cell"><div className="projects-name">
              <span className="projects-icon" aria-hidden="true">{published?.icon?<GameIcon icon={published.icon}/>:p.title.slice(0,2).toLocaleUpperCase(language)}</span>
              <div><a className="projects-title-link" href={href}>{p.title}</a>
                <small className="projects-meta">{p.game} · {p.owned?t('Owner','Власник'):t('Tester','Тестувальник')}</small></div>
            </div></td>
            <td className="projects-version" role="cell"><span className="projects-version-label">{t('Store','Магазин')} · </span>{published?.version?'v'+published.version:'—'}</td>
            <td role="cell"><ReleaseChip state={state}/></td>
            <td role="cell" className="projects-open"><a className="release-action" aria-label={t("Open ","Відкрити ")+p.title} href={href}><span>{t('Open','Відкрити')} </span>→</a></td>
          </tr>
        })}</tbody>
      </table>}
    </div>}
  </section>
}
