import type {ReactNode} from 'react'
import {GameIcon} from './cover'

type Props={
 className?:string; textClassName?:string; title:ReactNode; heading?:'h1'|'h2'|'h3'
 eyebrow?:ReactNode; meta?:ReactNode; icon?:string; iconSlot?:ReactNode
 initials?:{text:string; className:string}
}

// Keep the identity layout consistent; only the caller knows whether this
// title links to a game or the icon is an interactive draft upload.
export function GameTitle({className,textClassName,title,heading:Heading,eyebrow,meta,icon,iconSlot,initials}:Props){
 const glyph=icon&&<GameIcon icon={icon}/>
 return <div className={className}>
  {iconSlot??(initials?<span className={initials.className} aria-hidden="true">{glyph||initials.text}</span>:glyph)}
  <div className={textClassName}>
   {eyebrow}
   {Heading?<Heading>{title}</Heading>:title}
   {meta}
  </div>
 </div>
}
