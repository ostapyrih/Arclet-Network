import {pagePath} from './site-hosts'
import {DeveloperProjects} from './developer-projects'
import {ProjectAnalytics} from './project-analytics'

export function Developer({nick}:{nick:string}){
  const game=pagePath().match(/^\/developer\/games\/([\w.-]+)\/?$/)?.[1]||''
  return <div className="developer">
    <DeveloperProjects nick={nick} game={game} analytics={<ProjectAnalytics key={game} game={game}/>}/>
  </div>
}
