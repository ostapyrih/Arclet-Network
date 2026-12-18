import {useEffect,useRef} from 'react'
import {guides} from './service-settings'
import {t} from './language'

export type ServicePage='matches'|'runtime'|'awards'|'cloud-data'|'cloud-storage'
const docs:Record<ServicePage,readonly [string,string]>={
  matches:['matchmaking/#automatic-matchmaking','uk/matchmaking/#автоматичний-підбір'],
  runtime:['matchmaking/#runtime-instances','uk/matchmaking/#runtime-інстанси'],
  awards:['sdk-api/#online-and-local-boundaries','uk/sdk-api/#межі-мережі-й-локальних-функцій'],
  'cloud-data':['cloud-database/','uk/cloud-database/'],
  'cloud-storage':['cloud-files/','uk/cloud-files/'],
}
const docsBase='https://ostapyrih.github.io/Arclet-Docs/'

export function ServicesMenu({page,owner,awardsPending}:{page:ServicePage;owner:boolean;awardsPending:boolean}){
  const items:[ServicePage,string][]=[
    ['matches',guides.matches[0]],['runtime',guides.runtime[0]],['awards',guides.awards[0]],
  ]
  if(owner)items.push(['cloud-data','Cloud Database'],['cloud-storage','Cloud Storage'])
  const menu=useRef<HTMLElement>(null)
  useEffect(()=>{
    const nav=menu.current
    const active=nav?.querySelector('[aria-current=page]')
    if(!nav||!active||nav.scrollWidth<=nav.clientWidth)return
    const box=nav.getBoundingClientRect(),item=active.getBoundingClientRect()
    // Reveal the active service on narrow screens without scrolling the page.
    if(item.left<box.left)nav.scrollLeft+=item.left-box.left
    if(item.right>box.right)nav.scrollLeft+=item.right-box.right
  },[page])
  return <nav ref={menu} className="svc-menu" aria-label={t('Game services','Сервіси гри')}>
    {items.map(([id,label])=><a key={id} href={'#'+id} aria-current={page===id?'page':undefined}
      data-pending={owner&&id==='awards'&&awardsPending||undefined}>{label}</a>)}
  </nav>
}

export function ServiceDocs({page}:{page:ServicePage}){
  return <a className="svc-docs" href={docsBase+t(...docs[page])}>{t('Docs','Документація')}</a>
}
