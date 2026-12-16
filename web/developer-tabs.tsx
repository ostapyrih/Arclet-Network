type Tab={id:string;label:string;href:string}

// Real links preserve keyboard navigation, modifier clicks and Back/Forward.
export function DeveloperTabs({label,tabs,active,variant}:{
  label:string; tabs:Tab[]; active:string; variant?:'projects'
}){
  return <div className={'release-tabs-shell'+(variant==='projects'?' projects-tabs':'')}>
    <nav className="dev-nav release-tabs" aria-label={label}>{tabs.map(({id,label,href})=>
      <a key={id} href={href} aria-current={id===active?'page':undefined}>{label}</a>)}</nav>
  </div>
}
