import {
  mdiAlertCircleOutline, mdiBackupRestore, mdiBroom, mdiCheckCircleOutline, mdiChevronDown, mdiClockOutline,
  mdiLayersOutline, mdiLockOutline, mdiMinusCircleOutline, mdiPackageVariantClosed, mdiPulse,
  mdiPowerPlugOffOutline, mdiPowerPlugOutline, mdiShieldKeyOutline,
  mdiAccountGroupOutline, mdiAccountCircleOutline, mdiBatteryOutline, mdiBellOutline, mdiChartLine, mdiCheck, mdiClose, mdiConsole,
  mdiCogOutline, mdiContentCopy, mdiCubeOutline, mdiDownload, mdiEthernet, mdiEyeOffOutline,
  mdiEyeOutline, mdiFullscreen, mdiHarddisk, mdiHistory, mdiHomeOutline, mdiInformationOutline,
  mdiKeyOutline, mdiLan, mdiLinkVariant, mdiLogin, mdiLogout, mdiMagnify,
  mdiOpenInNew, mdiPencilOutline, mdiPlay, mdiPlus, mdiPower, mdiRefresh,
  mdiRestart, mdiServer, mdiSignalCellular3, mdiStop, mdiTextBoxOutline,
  mdiTrashCanOutline, mdiUndo, mdiViewGridOutline,
  mdiViewGridPlusOutline, mdiWifi, mdiWifiOff, mdiWrenchOutline
} from '@mdi/js';

// Build-time selection only. Keys are native MDI export names, without aliases.
const icons = {
  mdiAlertCircleOutline, mdiBackupRestore, mdiBroom, mdiCheckCircleOutline, mdiChevronDown, mdiClockOutline,
  mdiLayersOutline, mdiLockOutline, mdiMinusCircleOutline, mdiPackageVariantClosed, mdiPulse,
  mdiPowerPlugOffOutline, mdiPowerPlugOutline, mdiShieldKeyOutline,
  mdiAccountGroupOutline, mdiAccountCircleOutline, mdiBatteryOutline, mdiBellOutline, mdiChartLine, mdiCheck, mdiClose, mdiConsole,
  mdiCogOutline, mdiContentCopy, mdiCubeOutline, mdiDownload, mdiEthernet, mdiEyeOffOutline,
  mdiEyeOutline, mdiFullscreen, mdiHarddisk, mdiHistory, mdiHomeOutline, mdiInformationOutline,
  mdiKeyOutline, mdiLan, mdiLinkVariant, mdiLogin, mdiLogout, mdiMagnify,
  mdiOpenInNew, mdiPencilOutline, mdiPlay, mdiPlus, mdiPower, mdiRefresh,
  mdiRestart, mdiServer, mdiSignalCellular3, mdiStop, mdiTextBoxOutline,
  mdiTrashCanOutline, mdiUndo, mdiViewGridOutline,
  mdiViewGridPlusOutline, mdiWifi, mdiWifiOff, mdiWrenchOutline
};

export function iconStyles() {
  return Object.entries(icons).map(([name, path]) => {
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="${path}"/></svg>`;
    const selector = `[data-icon="${name}"]` + (name === 'mdiEyeOffOutline' ? ',[data-icon="mdiEyeOutline"][aria-pressed="true"]' : '');
    return `${selector}{--action-icon:url("data:image/svg+xml,${encodeURIComponent(svg)}")}`;
  }).join('\n');
}
