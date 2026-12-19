import type {ReactNode} from 'react'

function ActionGlyph({children}:{children:ReactNode}){
 return <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"
  strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">{children}</svg>
}

export function PencilIcon(){
 return <ActionGlyph><path d="M12 19h8M5 19l4-1L19 8l-3-3L6 15zM14 7l3 3"/></ActionGlyph>
}

export function UnlinkIcon(){
 return <ActionGlyph><path d="m8 16-1 1a3 3 0 0 1-4-4l4-4a3 3 0 0 1 4 0m5-1 1-1a3 3 0 0 1 4 4l-4 4a3 3 0 0 1-4 0M3 3l18 18"/></ActionGlyph>
}
