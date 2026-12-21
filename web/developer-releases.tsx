import type {BuildCompatibility} from './build-compatibility'
import type {PackageInspection} from './build-inspection'
import {formatGameVersion as version} from './game-version'
import {t} from './language'

export type Build = {
  policy:number; sha512:string; release_digest:string; target?:string|null; version:number; bytes:number; architectures:string; published:boolean; test_shared?:boolean; test_expires_at?:string|null; test_expired?:boolean; compatibility?:BuildCompatibility|null; package_inspection?:PackageInspection|null
}
export type Submission = {
  id:number; sha512:string|null; listing_only:boolean; status:'review'|'changes'|'approved'|'published';
  comment:string; dispatch_at:string|null; wasm_registered:boolean|null; workflow_run:number|null; workflow_failed:boolean
}
export type Upload = {
  version:number; source_digest:string; source_bytes:number; sdk:string;
  targets:{target:string; status:'queued'|'building'|'built'|'failed'; error:string; compiler:string; sha512:string|null}[]
}
// One release is one upload: the same sources built for each console.
export type Release = {digest:string; version:number; builds:Build[]; upload?:Upload}
export function groupReleases(builds:Build[],uploads:Upload[]=[]):Release[]{
  const releases=new Map<string,Release>(uploads.map(u=>[u.source_digest,{digest:u.source_digest,version:u.version,builds:[],upload:u}]))
  for(const build of builds){
    const known=releases.get(build.release_digest)
    if(known)known.builds.push(build)
    else releases.set(build.release_digest,{digest:build.release_digest,version:build.version,builds:[build]})
  }
  return [...releases.values()].sort((a,b)=>b.version-a.version)
}
export const targetName=(target?:string|null)=>target==='esp32'?'ESP32':target==='esp32s3'?'ESP32-S3':target??''
export const releaseWorking=(r:Release)=>!!r.upload?.targets.some(x=>x.status==='queued'||x.status==='building')
export type State = {text:string; tone:'live'|'wait'|'draft'}

export const inReview = (s:Submission) => s.status==='review'||s.status==='approved'&&(!s.listing_only||!!s.dispatch_at)
export function reviewState(s:Submission):State{
  switch(s.status){
    case 'review':return {text:t('In review','На перевірці'),tone:'wait'}
    case 'changes':return {text:t('Changes requested','Потрібні зміни'),tone:'wait'}
    case 'approved':return {text:s.workflow_failed?t('Publishing failed','Помилка публікації')
      :s.dispatch_at?t('Publishing','Публікується')
      :t('Approved · not published','Схвалено · не опубліковано'),tone:'wait'}
    case 'published':return {text:t('Published','Опубліковано'),tone:'live'}
  }
}

export function ReleaseChip({state}:{state:State}){
  return <span className={'release-chip '+state.tone}>{state.text}</span>
}

type OverviewProps = {
  buildsURL:string; listingURL:string; published?:number; owner:boolean; listingPublished:boolean; listingChanged:boolean;
  listingReview?:Submission; buildReview?:Submission; buildReviewVersion?:number;
}

export function ProjectOverview({buildsURL,listingURL,published,owner,listingPublished,listingChanged,listingReview,buildReview,buildReviewVersion}:OverviewProps){
  const built=published!==undefined
  const pendingBuildVersion=buildReviewVersion!==undefined?'v'+version(buildReviewVersion):''
  const state=buildReview&&reviewState(buildReview)
  const listingState=listingReview&&reviewState(listingReview)
  const publishedState:State={text:t('Published','Опубліковано'),tone:'live'}
  const unpublishedState:State={text:t('Not published','Не опубліковано'),tone:'draft'}
  const listingLabel=listingState?.text??(listingPublished
    ?listingChanged?t('Saved changes','Збережені зміни'):t('Up to date','Актуальний')
    :t('Not published','Не опубліковано'))
  const listingInfo=listingReview?.comment||(!listingPublished?t('A first release needs a build and a listing.','Перший реліз потребує збірки та лістингу.')
    :listingReview?listingChanged?t('There are also saved changes in the draft.','У чернетці також є збережені зміни.')
      :t('Players still see the published listing.','Гравці поки бачать опублікований лістинг.')
    :listingChanged?t('Review the saved changes in Store listing.','Перегляньте збережені зміни в лістингу.')
    :t('No saved changes to submit.','Немає збережених змін для подання.'))
  return <>
    <div className="release-board">
      <section className="release-card">
        <div className="release-card-head">
          <div><h2 className="release-eyebrow">{t('Build in Store','Збірка в магазині')}</h2>
            <strong className="release-main-text">{built?'v'+version(published):listingPublished?t('Version unavailable','Версія недоступна'):unpublishedState.text}</strong>
          </div>
          <ReleaseChip state={built||listingPublished?publishedState:unpublishedState}/>
        </div>
        <p className="release-info">{built?t('This is the version players install today.','Цю версію зараз встановлюють гравці.')
          :listingPublished?t('The game is published, but the Store version could not be loaded.','Гру опубліковано, але версію в магазині не вдалося завантажити.')
          :t('Players cannot install this game from the Store yet.','Гравці ще не можуть встановити гру з магазину.')}</p>
        <div className="release-card-foot">
          <span>{state?[pendingBuildVersion,state.text].filter(Boolean).join(' · '):t('Release history and private builds','Історія версій і приватні збірки')}</span>
          <a className="release-action" href={buildsURL}>{t('All builds','Усі збірки')} →</a>
        </div>
      </section>
      {owner&&<section className="release-card">
        <div className="release-card-head">
          <div><h2 className="release-eyebrow">{t('Listing in Store','Лістинг у магазині')}</h2>
            <strong className="release-main-text">{listingLabel}</strong></div>
          <ReleaseChip state={listingPublished?publishedState:unpublishedState}/>
        </div>
        <p className="release-info">{listingInfo}</p>
        <div className="release-card-foot">
          <span>{t('Cover, description and screenshots','Кавер, опис і скріншоти')}</span>
          <a className="release-action" href={listingURL}>{t('Edit listing','Редагувати лістинг')} →</a>
        </div>
      </section>}
    </div>
    {owner&&buildReview&&state&&<section className="release-card release-focus">
      <div className="release-card-head">
        <div className="release-focus-copy">
          <span className="release-glyph" aria-hidden="true">◷</span>
          <div><h2>{[t('Build','Збірка'),pendingBuildVersion,'·',state.text].filter(Boolean).join(' ')}</h2>
            <p className="release-info">{buildReview.comment||(built
              ?t(`v${version(published)} stays in the Store until the new build is published.`,`У магазині лишається v${version(published)}, доки нову збірку не опублікують.`)
              :t('This build is not yet available in the Store.','Ця збірка ще недоступна в магазині.'))}</p>
          </div>
        </div>
        <a className="release-action" href={buildsURL+(buildReview.sha512?'#build-'+buildReview.sha512:'')}>{t('View submission','Переглянути заявку')} →</a>
      </div>
    </section>}
  </>
}
