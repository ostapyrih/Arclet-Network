import {formatGameVersion,parseGameVersion} from './game-version'

type Copy={en:string;uk:string}
const tinyDungeon={
 id:'tinydungeon',version:'0.1.0',reviewId:5,minSystem:'0.1.28',
 // Review #5 identifies the submitted build; sha512 identifies its public,
 // signed artifact. The port source named in the listing specifies this OS.
 // https://github.com/ostapyrih/Arclet/blob/87d4b498a2154638f5d9d70ced82fd5f3e6805c1/games/tinydungeon/game.json
 build:'f6431334b867fa7166741f9a077c6db9c2b2d3833cc09cbcf2c344a6b38d985dfde5967d7a150c0c3bce444cac73a6d1b39c30cd36db713d828abbc23f338f31',
 artifact:'72d49f6bdb5c43e47e818ea533e7e3a5d300cd44f5bfe3197d501a91a0b2d972dc285fba40442f4ceec4cadd897a947b676a97240ac7990c9639699e6666c200'
}
function removeRepeatedRequirement(text:string,sentence:string){
 const end=text.indexOf('\n\n')
 const intro=end===-1?text:text.slice(0,end)
 const suffix=end===-1?'':text.slice(end)
 return intro.endsWith(' '+sentence)?intro.slice(0,-sentence.length-1)+suffix:text
}

export function storeSystemVersion(entry:Readonly<Record<string,unknown>>,description:Copy){
 const knownRelease=entry.id===tinyDungeon.id&&entry.version===tinyDungeon.version&&entry.review_id===tinyDungeon.reviewId
  &&entry.build_sha512===tinyDungeon.build&&entry.sha512===tinyDungeon.artifact
 const declared=parseGameVersion(entry.min_system)
 // This fallback is presentation only. The signed catalog remains the source
 // of truth for eligibility on the console; other releases get no fallback.
 const systemVersion=declared?formatGameVersion(declared):knownRelease&&(declared===0||entry.min_system===undefined)
  ?tinyDungeon.minSystem:undefined
 if(!knownRelease||systemVersion!==tinyDungeon.minSystem)return {systemVersion,description}
 return {systemVersion,description:{
  en:removeRepeatedRequirement(description.en,'Requires Arclet OS 0.1.28 or newer.'),
  uk:removeRepeatedRequirement(description.uk,'Потрібна Arclet OS 0.1.28 або новіша.')
 }}
}
