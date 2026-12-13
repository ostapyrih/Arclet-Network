// Decorative pixel art. Game screenshots, when published, appear separately.
export function Cover({id}:{id:string}){
 const blocks=id==='ardubreakout'
 const n=(count:number)=>Array.from({length:count},(_,i)=>i)
 return <svg className="cover" aria-hidden="true" viewBox="0 0 160 80" preserveAspectRatio="xMidYMid slice" shapeRendering="crispEdges">
  <rect width="160" height="80" fill={blocks?'#292154':'#483477'}/>
  {!blocks&&<>
   {['#77529a','#b96298','#f58280','#ffad73','#ffda86'].map((fill,i)=>
    <rect key={fill} y={14+i*9} width="160" height="10" fill={fill}/>)}
   <circle cx="105" cy="36" r="18" fill="#fff3ac"/>
   <path fill="#feaa76" d="M66 33h31v2H66zM118 39h30v2h-30zM80 44h53v2H80z"/>
  </>}
  {n(35).map(i=><rect key={i} x={i*37%160} y={i*17%(blocks?80:23)} width="1" height="1" fill="#ffeac5"/>)}
  {blocks?<g transform="translate(40 0)">
   {n(50).map(i=>[14,24,25,33,36,43,44,45,46,47].includes(i)?null:
    <g key={i} transform={'translate('+((i%10)*10-10)+' '+(9+Math.floor(i/10)*7)+')'}>
     <rect width="9" height="6" fill={['#fe707b','#ffad6e','#ffe780','#bafa79','#65dbe4'][Math.floor(i/10)]}/>
     <rect width="9" height="1" fill="#fff" opacity=".55"/>
    </g>)}
   <path fill="#c694ff" d="M50 46h3v3h-3zM55 51h3v3h-3z"/>
   <path fill="white" d="M59 55h5v5h-5zM42 67h31v4H42z"/>
   <path fill="#fe7083" d="M42 67h5v4h-5zM68 67h5v4h-5z"/>
  </g>:<>
   {['#b06085','#613e79','#342859'].map((fill,i)=><g key={fill} fill={fill}>
    {n(80).map(x=><rect key={x} x={2*x} y={Math.floor(43+9*i+8*Math.sin(x*.18+i*4)+3*Math.cos(.48*x+i))} width="2" height="52"/>)}
   </g>)}
   <path fill="#161834" d="M0 64h35v-4h34v9h34v-6h13v-4h44v21H0z"/>
   {[4,17,28,49,60,125,133,144,153].map((x,i)=><path key={x} fill="#161834" transform={'translate('+x+' 67) scale('+(1+i%3*.45)+')'} d="M-1 0v-5h-5l4-6h-3l4-6h-2l3-7 3 7H1l4 6H2l4 6H1v5z"/>)}
   <path fill="#171530" d="M102 63v-6h2v-5h-1v-5h2v-2h6v2h2v5h-2v5h2v6h-4v-3h-3v3z"/>
   <path fill="#ffb16d" d="M104 48h4v3h-4z"/>
   <path fill="#e54857" d="M103 52h10v-2h6v-2h4v3h-3v2h-5v2h-4v4h-7z"/>
  </>}
 </svg>
}
