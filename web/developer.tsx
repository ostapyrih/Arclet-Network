import {DeveloperProjects} from './developer-projects'
import {ProjectAnalytics} from './project-analytics'

export function Developer(){
  const game=location.pathname.match(/^\/developer\/games\/([\w.-]+)\/?$/)?.[1]||''
  return <div className="developer">
    <DeveloperProjects game={game} analytics={<ProjectAnalytics key={game} game={game}/>}/>
  </div>
}
