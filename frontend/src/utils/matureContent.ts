const MATURE_CONTENT_PREFERENCE_KEY = 'gam-show-mature-content';

export function getMatureContentPreference(): boolean {
  try {
    return sessionStorage.getItem(MATURE_CONTENT_PREFERENCE_KEY) === 'true';
  } catch {
    return false;
  }
}

export function setMatureContentPreference(enabled: boolean): void {
  try {
    sessionStorage.setItem(MATURE_CONTENT_PREFERENCE_KEY, String(enabled));
  } catch {
    // The preference remains active for the current page even if storage is unavailable.
  }
}
