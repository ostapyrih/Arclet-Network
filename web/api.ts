// The sections of arcletos.com on their own subdomains share the main host's API
// and so its sign-in. Every other host serves its own API.
export const apiOrigin=/^(store|admin|id|developer)\.arcletos\.com$/.test(location.hostname)?'https://arcletos.com':''

export const apiURL=(path:string)=>apiOrigin+path

// The session cookie belongs to the main host.
export function apiFetch(path:string,init:RequestInit={}){
 return fetch(apiURL(path),{credentials:'include',...init})
}
