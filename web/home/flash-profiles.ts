export const profiles = [
 {id:'breadboard-mono', name:'Breadboard Mono', chip:'ESP32', mb:4, detail:'SH1106 · 128 × 64'},
 {id:'devkit-color', name:'DevKit Color', chip:'ESP32', mb:4, detail:'ST7789 · 320 × 240'},
 {id:'gamepad-color', name:'Gamepad Color', chip:'ESP32', mb:4, detail:'ILI9341 · 320 × 240'},
 {id:'heltec-v3', name:'Heltec WiFi LoRa 32 V3', chip:'ESP32-S3', mb:8, detail:'SSD1306 · 128 × 64'},
 {id:'h1-s3-r1', name:'Arclet H1', chip:'ESP32-S3', mb:16, detail:'ST7789 · 320 × 240'},
 {id:'kodeck-v05', name:'Kodeck v0.5', chip:'ESP32-S3', mb:16, detail:'ILI9341V · 320 × 240'},
] as const
export function compatible(chip:string,mb:number,available:string[]){
 return profiles.filter(p=>p.chip===chip&&p.mb<=mb&&available.includes(p.id))
}
export function flashMB(value:string|undefined){
 const match=value?.match(/^(\d+)MB(?:-c1)?$/)
 return match?Number(match[1]):0
}
