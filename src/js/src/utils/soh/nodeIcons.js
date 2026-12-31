// The image of each node icon key (see osIconKey in flowModel.js), for the
// graph's cards and pills and for the image exports.
import CentOS from '@/assets/imgs/centos.png';
import Firewall from '@/assets/imgs/firewall.png';
import Linux from '@/assets/imgs/linux.png';
import RedHat from '@/assets/imgs/redhat.png';
import Router from '@/assets/imgs/router.png';
import VLAN from '@/assets/imgs/vlan.png';
import Windows from '@/assets/imgs/windows.png';

export const NODE_ICONS = Object.freeze({
  linux: Linux,
  centos: CentOS,
  rhel: RedHat,
  windows: Windows,
  router: Router,
  firewall: Firewall,
  vlan: VLAN,
});
