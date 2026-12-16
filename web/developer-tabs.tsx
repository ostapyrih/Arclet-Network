import {useEffect,useLayoutEffect,useRef,useState} from 'react'

type Tab={id:string;label:string;href:string}

function reveal(nav:HTMLElement,link:HTMLElement){
  const outer=nav.getBoundingClientRect(), inner=link.getBoundingClientRect()
  const trailing=nav.scrollWidth>nav.clientWidth?24:5
  if(inner.left<outer.left+5)nav.scrollLeft+=inner.left-outer.left-5
  else if(inner.right>outer.right-trailing)nav.scrollLeft+=inner.right-outer.right+trailing
}

// Native links keep keyboard navigation, modifier clicks and Back/Forward.
export function DeveloperTabs({label,tabs,active,variant}:{
  label:string; tabs:Tab[]; active:string; variant?:'projects'
}){
  const nav=useRef<HTMLElement>(null)
  const [more,setMore]=useState(false)
  const items=tabs.length
  useLayoutEffect(()=>{
    const list=nav.current!
    const link=list.querySelector<HTMLElement>('[aria-current="page"]')
    if(link)reveal(list,link)
  },[active,items])
  useEffect(()=>{
    const list=nav.current!
    const update=()=>setMore(list.scrollWidth-list.clientWidth-list.scrollLeft>2)
    const resize=new ResizeObserver(()=>{
      const link=list.querySelector<HTMLElement>('[aria-current="page"]')
      if(link&&!list.matches(':focus-within'))reveal(list,link)
      update()
    })
    resize.observe(list)
    list.addEventListener('scroll',update,{passive:true})
    update()
    return ()=>{resize.disconnect();list.removeEventListener('scroll',update)}
  },[items])
  return <div className={'release-tabs-shell'+(variant==='projects'?' projects-tabs':'')}>
    <nav ref={nav} className="dev-nav release-tabs" data-more={more?true:undefined} aria-label={label}>{tabs.map(({id,label,href})=>
      <a key={id} href={href} aria-current={id===active?'page':undefined}
        onFocus={e=>{if(e.currentTarget.matches(':focus-visible'))reveal(nav.current!,e.currentTarget)}}>{label}</a>)}</nav>
    {more&&<span className="release-tabs-more" aria-hidden="true">›</span>}
  </div>
}
