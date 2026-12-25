import {apiOrigin} from './site-hosts'

export const apiURL=(path:string)=>apiOrigin+path

// The session cookie belongs to the main host.
export function apiFetch(path:string,init:RequestInit={}){
 return fetch(apiURL(path),{credentials:'include',...init})
}
