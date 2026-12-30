import { ESPLoader, Transport } from 'esptool-js'
import { compatible, flashMB } from './flash-profiles'
import './locale'
type Image = {board:string,size:number,sha256:string}
type Catalog = {version:string,images:Image[]}
const uk=document.documentElement.lang==='uk'
const t=(en:string,ua:string)=>uk?ua:en
const el=<T extends HTMLElement>(id:string)=>document.getElementById(id) as T
const connect=el<HTMLButtonElement>('flash-connect'), disconnect=el<HTMLButtonElement>('flash-disconnect')
const install=el<HTMLButtonElement>('flash-install'), select=el<HTMLSelectElement>('flash-board')
const confirm=el<HTMLInputElement>('flash-confirm'), status=el('flash-status'), detected=el('flash-detected')
const progress=el<HTMLProgressElement>('flash-progress'), log=el('flash-log'), installPanel=el('flash-install-panel')
let transport:Transport|undefined, loader:ESPLoader|undefined, catalog:Catalog|undefined
let chip='',mb=0,busy=false
const append=(s:string)=>{log.textContent=(log.textContent+s).slice(-18000);log.scrollTop=log.scrollHeight}
const terminal={clean:()=>{log.textContent=''},write:append,writeLine:(s:string)=>append(s+'\n')}
const message=(s:string)=>{status.textContent=s}
const steps=Array.from(document.querySelectorAll<HTMLElement>('.flash-step'))
const setStep=(index:number)=>{steps.forEach((s,i)=>{s.classList.toggle('active',i===index);s.classList.toggle('done',i<index);if(i===index)s.setAttribute('aria-current','step');else s.removeAttribute('aria-current')})}
const candidates=()=>compatible(chip,mb,catalog?.images.map(x=>x.board)??[])
function update(){
 connect.disabled=busy||!!transport||!('serial' in navigator)
 disconnect.disabled=busy||!transport
 select.disabled=busy||!loader
 confirm.disabled=busy||!loader
 install.disabled=busy||!loader||!confirm.checked||!candidates().some(p=>p.id===select.value)
}
function render(){
 setStep(1)
 el('flash-heading').textContent=t('Choose your board','Вибери плату')
 select.replaceChildren()
 const list=candidates()
 select.add(new Option(t('Choose your exact board','Вибери точну плату'),''))
 for(const p of list) select.add(new Option(p.name+' · '+p.detail,p.id))
 if(list.length===1)select.value=list[0].id
 confirm.checked=false
 installPanel.hidden=!list.length
 detected.textContent=chip?chip+' · '+(mb?mb+' MB flash':t('flash size unknown','обсяг флешу невідомий')):''
 if(!list.length)message(t('No verified compatible factory image found.','Сумісного заводського образу не знайдено.'))
 else if(list.length===1)message(t('One compatible profile found. Confirm the exact board before installing.','Знайдено один сумісний профіль. Підтвердь точну плату перед встановленням.'))
 else message(t('Several compatible boards found. Choose the exact model and display.','Знайдено кілька сумісних плат. Вибери точну модель і дисплей.'))
 update()
}
async function close(){
 const old=transport
 transport=undefined;loader=undefined;chip='';mb=0;catalog=undefined
 if(old)await old.disconnect().catch(()=>{})
 select.replaceChildren();confirm.checked=false;installPanel.hidden=true;detected.textContent=''
 setStep(0)
 el('flash-heading').textContent=t('Connect your console','Підключи консоль')
 update()
}
connect.addEventListener('click',async()=>{
 busy=true;update();progress.hidden=true
 try{
  message(t('Select your USB device…','Вибери USB-пристрій…'))
  const port=await navigator.serial.requestPort()
  transport=new Transport(port)
  message(t('Detecting hardware…','Визначаю обладнання…'))
  const current=new ESPLoader({transport,baudrate:115200,terminal})
  await current.main()
  chip=current.chip.CHIP_NAME.toUpperCase()
  mb=flashMB(await current.detectFlashSize())
  loader=current
  const res=await fetch('/flash/catalog',{cache:'no-store'})
  if(!res.ok)throw Error('catalog unavailable')
  catalog=await res.json() as Catalog
  el('flash-version').textContent=catalog.version
  render()
 }catch(err){
  await close()
  message(t('Connection or firmware lookup failed. Check USB, BOOT mode, and try again.','Не вдалося підключитись або отримати прошивку. Перевір USB, режим BOOT і спробуй знову.'))
  append(String(err)+'\n')
 }finally{busy=false;update()}
})
disconnect.addEventListener('click',async()=>{busy=true;update();await close();busy=false;message(t('Disconnected.','Від’єднано.'));update()})
select.addEventListener('change',()=>{confirm.checked=false;update()})
confirm.addEventListener('change',update)
install.addEventListener('click',async()=>{
 const selected=candidates().find(p=>p.id===select.value)
 const image=catalog?.images.find(i=>i.board===selected?.id)
 if(!loader||!selected||!image||!catalog||!confirm.checked||busy)return
 busy=true;setStep(2);update();progress.hidden=false;progress.value=0
 try{
  message(t('Downloading and verifying firmware…','Завантажую і перевіряю прошивку…'))
  const res=await fetch('/flash/firmware/'+encodeURIComponent(catalog.version)+'/'+encodeURIComponent(image.board))
  if(!res.ok)throw Error('download failed')
  const data=await res.arrayBuffer()
  const sha=Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',data)),b=>b.toString(16).padStart(2,'0')).join('')
  if(data.byteLength!==image.size||sha!==image.sha256||data.byteLength>mb*1024*1024)throw Error('firmware verification failed')
  message(t('Installing '+selected.name+'… Keep USB connected.','Встановлюю '+selected.name+'… Не від’єднуй USB.'))
  await loader.writeFlash({fileArray:[{data:new Uint8Array(data),address:0}],flashSize:'keep',flashMode:'keep',flashFreq:'keep',eraseAll:false,compress:true,reportProgress:(_,written,total)=>{progress.value=written/total*100}})
  progress.value=100
  await loader.after('hard_reset')
  await close()
  setStep(2)
  el('flash-heading').textContent=t('Installation complete','Встановлення завершено')
  message(t('Arclet OS installed. Your console should reboot now.','Arclet OS встановлено. Консоль має перезавантажитися.'))
 }catch(err){append(String(err)+'\n');await close();message(t('Installation failed. Reconnect in BOOT mode and try again.','Встановлення не вдалося. Підключись у режимі BOOT і спробуй знову.'))}
 finally{busy=false;update()}
})
if(!('serial' in navigator))message(t('Web Serial is unavailable. Open this page in Chrome or Edge on a desktop computer.','Web Serial недоступний. Відкрий сторінку у Chrome або Edge на комп’ютері.'))
update()
