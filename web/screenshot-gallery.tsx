import {useId,useRef,useState} from 'react'
import {t} from './language'
import {ModalFrame} from './modal-frame'

export function ScreenshotGallery({name,images}:{name:string;images:string[]}){
 const titleId=useId()
 const [index,select]=useState<number>()
 const thumbnail=useRef<HTMLAnchorElement>(null)
 const gesture=useRef<{id:number;x:number;y:number}>(undefined)
 const count=images.length
 const current=index??0
 const position=(i:number)=>t(`Screenshot ${i+1} of ${count}`,`Скріншот ${i+1} із ${count}`)
 const step=(direction:number)=>select(i=>i===undefined?i:(i+direction+count)%count)

 return <section aria-labelledby={titleId}>
  <h2 id={titleId}>{t('Screenshots','Скріншоти')}</h2>
  <ul className="screenshot-gallery">{images.map((src,i)=><li key={src}>
   <a href={src} target="_blank" rel="noopener" aria-haspopup="dialog"
    onClick={e=>{
     if(e.button!==0||e.ctrlKey||e.metaKey||e.altKey||e.shiftKey||typeof HTMLDialogElement==='undefined'||!HTMLDialogElement.prototype.showModal)return
     e.preventDefault()
     thumbnail.current=e.currentTarget
     select(i)
    }}>
    <img src={src} loading="lazy" alt={`${name} · ${position(i)}`}/>
   </a>
  </li>)}</ul>
  <ModalFrame open={index!==undefined} opener={thumbnail.current} className="screenshot-viewer"
   label={t(`${name} screenshots`,`Скріншоти гри ${name}`)} dismissBackdrop
   onDismiss={()=>{select(undefined);gesture.current=undefined}}
   onKeyDown={e=>{
    if(count<2||e.altKey||e.ctrlKey||e.metaKey||!(e.key==='ArrowLeft'||e.key==='ArrowRight'))return
    e.preventDefault()
    step(e.key==='ArrowLeft'?-1:1)
   }}>{close=><>
   <header className="screenshot-viewer-header">
    <strong>{name}</strong>
    <button data-dialog-focus type="button" aria-label={t('Close screenshot viewer','Закрити переглядач')}
     onClick={close}>
     <svg aria-hidden="true" viewBox="0 0 24 24"><path d="M6 6l12 12M18 6L6 18"/></svg>
    </button>
   </header>
   <div className="screenshot-viewer-stage"
    onPointerDown={e=>{gesture.current=e.pointerType==='touch'&&e.isPrimary?{id:e.pointerId,x:e.clientX,y:e.clientY}:undefined}}
    onPointerCancel={()=>{gesture.current=undefined}}
    onPointerUp={e=>{
     const start=gesture.current
     gesture.current=undefined
     if(!start||start.id!==e.pointerId||count<2)return
     const dx=e.clientX-start.x,dy=e.clientY-start.y
     if(Math.abs(dx)>=45&&Math.abs(dx)>Math.abs(dy)*1.5)step(dx>0?-1:1)
    }}>
    {index!==undefined&&<img src={images[current]} alt={`${name} · ${position(current)}`} draggable={false}/>}
   </div>
   <footer className="screenshot-viewer-controls">
    {count>1&&<button type="button" aria-label={t('Previous screenshot','Попередній скріншот')} onClick={()=>step(-1)}>
     <svg aria-hidden="true" viewBox="0 0 24 24"><path d="m15 6-6 6 6 6"/></svg>
    </button>}
    <span role="status" aria-label={position(current)}>{current+1} / {count}</span>
    {count>1&&<button type="button" aria-label={t('Next screenshot','Наступний скріншот')} onClick={()=>step(1)}>
     <svg aria-hidden="true" viewBox="0 0 24 24"><path d="m9 6 6 6-6 6"/></svg>
    </button>}
   </footer>
  </>}</ModalFrame>
 </section>
}
