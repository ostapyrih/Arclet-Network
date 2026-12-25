import {pageURL} from './site-hosts'
import {developerDocsURL,studioURL} from './developer-docs'
import {t} from './language'
import {storePath} from './site-route'

export function SiteFooter(){
  return <footer className="arc-footer" role="contentinfo">
    <div className="arc-footer-brand">
      <strong>Arclet</strong>
      <p>{t('Open-source gaming platform for handheld consoles.','Відкрита ігрова платформа для портативних консолей.')}</p>
    </div>
    <nav aria-label={t('Footer links','Посилання у футері')}>
      <a href={pageURL(storePath)}>{t('Store','Магазин')}</a>
      <a href={studioURL}>Arclet Studio</a>
      <a href={developerDocsURL} rel="noreferrer">{t('For developers','Для розробників')}</a>
      <a href={developerDocsURL+'start/'} rel="noreferrer">{t('Docs','Документація')}</a>
      <a href="https://github.com/ostapyrih/Arclet" rel="noreferrer">GitHub</a>
      <a href="https://hackaday.io/project/207746-arclet-an-open-source-gaming-platform-for-esp32" rel="noreferrer">{t('Project log','Щоденник проєкту')}</a>
      <a href="https://github.com/sponsors/ostapyrih" rel="noreferrer">{t('Support Arclet','Підтримати Arclet')}</a>
    </nav>
  </footer>
}
