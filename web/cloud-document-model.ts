export type FieldKind='string'|'number'|'boolean'|'null'|'object'|'array'
export type Value={kind:'string'|'number';text:string}|{kind:'boolean';value:boolean}|{kind:'null'}|{kind:'object'|'array';children:Field[]}
export type Field={id:number;key:string;value:Value;existingEmptyKey?:boolean}
let nextId=0
export const field=(key:string,value:Value):Field=>({id:++nextId,key,value})
export function emptyValue(kind:FieldKind):Value{
 switch(kind){
 case 'string':return {kind,text:''}
 case 'number':return {kind,text:'0'}
 case 'boolean':return {kind,value:false}
 case 'null':return {kind}
 default:return {kind,children:[]}
 }
}
const number=/^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?/
// Parse only scalar strings with JSON.parse. Number tokens stay as text so a
// developer can edit a nearby field without rounding a 64-bit identifier.
export function readFields(source:string):Field[]{
 let i=0
 const bad=():never=>{throw new Error('invalid_json')}
 const ws=()=>{while(i<source.length&&' \t\r\n'.includes(source[i]))i++}
 const take=(x:string)=>{ws();if(source[i]!==x)return false;i++;return true}
 const str=():string=>{
  ws();if(source[i]!=='"')return bad()
  const at=i++
  while(i<source.length){const c=source[i++];if(c==='\\')i++;else if(c==='"')return JSON.parse(source.slice(at,i))}
  return bad()
 }
 const val=(depth:number):Value=>{
  if(depth>32)return bad()
  ws()
  if(source[i]==='{'){
   i++
   const children:Field[]=[];const keys=new Set<string>()
   if(!take('}')){
    do{const key=str();if(!take(':')||keys.has(key))return bad();keys.add(key);children.push({...field(key,val(depth+1)),existingEmptyKey:key===''})}while(take(','))
    if(!take('}'))return bad()
   }
   return {kind:'object',children}
  }
  if(source[i]==='['){
   i++
   const children:Field[]=[]
   if(!take(']')){
    do{children.push(field('',val(depth+1)))}while(take(','))
    if(!take(']'))return bad()
   }
   return {kind:'array',children}
  }
  if(source[i]==='"')return {kind:'string',text:str()}
  if(source.startsWith('true',i)){i+=4;return {kind:'boolean',value:true}}
  if(source.startsWith('false',i)){i+=5;return {kind:'boolean',value:false}}
  if(source.startsWith('null',i)){i+=4;return {kind:'null'}}
  const match=number.exec(source.slice(i));if(!match)return bad()
  i+=match[0].length;return {kind:'number',text:match[0]}
 }
 const root=val(0);ws()
 if(i!==source.length||root.kind!=='object')return bad()
 return root.children
}
export function writeFields(fields:Field[]):string{
 function object(rows:Field[],depth:number){
  const keys=new Set<string>()
  return '{'+rows.map(row=>{
   if(row.key===''&&!row.existingEmptyKey)throw new Error('empty_field_key')
   if(keys.has(row.key))throw new Error('duplicate_key')
   keys.add(row.key)
   return JSON.stringify(row.key)+':'+encode(row.value,depth+1)
  }).join(',')+'}'
 }
 function encode(v:Value,depth:number):string{
  if(depth>32)throw new Error('depth')
  switch(v.kind){
  case 'string':return JSON.stringify(v.text)
  case 'number':{
   const text=v.text.trim()
   if(number.exec(text)?.[0]!==text)throw new Error('number')
   return text
  }
  case 'boolean':return String(v.value)
  case 'null':return 'null'
  case 'object':return object(v.children,depth)
  case 'array':return '['+v.children.map(x=>encode(x.value,depth+1)).join(',')+']'
  }
 }
 return object(fields,0)
}
