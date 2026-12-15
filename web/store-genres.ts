import {t} from './language'

// These values are also validated by Network and the Store publisher. A
// game's category is frozen in the review, not taken from a later draft.
export const storeGenres=[
 {value:'action',label:t('Action','Екшн')},
 {value:'adventure',label:t('Adventure','Пригоди')},
 {value:'arcade',label:t('Arcade','Аркада')},
 {value:'puzzle',label:t('Puzzle','Головоломка')},
 {value:'platformer',label:t('Platformer','Платформер')},
 {value:'rpg',label:t('Role-playing','Рольова гра')},
 {value:'racing',label:t('Racing','Перегони')},
 {value:'simulation',label:t('Simulation','Симулятор')},
 {value:'sports',label:t('Sports','Спорт')},
 {value:'strategy',label:t('Strategy','Стратегія')},
 {value:'other',label:t('Other','Інше')}
]
export const isStoreGenre=(value?:string|null)=>storeGenres.some(g=>g.value===value)
export const genreLabel=(value?:string|null)=>storeGenres.find(g=>g.value===value)?.label??''
const historic=new Map([['microcity','simulation'],['tinydungeon','rpg']])
export const catalogGenre=(game:{id:string;genre?:string})=>isStoreGenre(game.genre)?game.genre!:(historic.get(game.id)??'other')
