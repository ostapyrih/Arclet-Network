import {pageURL} from './site-hosts'
import {t} from './language'

export const developerDocsURL=t('https://ostapyrih.github.io/Arclet-Docs/','https://ostapyrih.github.io/Arclet-Docs/uk/')

export const studioURL=pageURL(t('/studio/','/studio/?lang=uk'))
export const cliDocsURL=developerDocsURL+'cli/'
export const cliShipURL=developerDocsURL+'cli-ship/'

export function DeveloperDocsLink(){
  return <a className="developer-docs-link" href={developerDocsURL}>
    {t('Docs','Документація')} <span aria-hidden="true">↗</span>
  </a>
}

export function DeveloperWorkspaceLabel(){
  return <div className="developer-workspace-links">
    <span className="release-workspace">{t('Developer Console','Кабінет розробника')}</span>
    <DeveloperDocsLink/>
    <a className="developer-docs-link" href={studioURL}>Arclet Studio</a>
  </div>
}
