// Fork addition: the "Security" menu group. The security dashboard is its
// first item, the user audit panel its second.
import { SafetyCertificateOutlined, GlobalOutlined } from '@ant-design/icons';
import { PERM_ADMIN_READ } from '../utils/permissions';
import securityAudit from './securityAudit';

const security = {
    id: 'group-security',
    title: 'menu-items.security',
    type: 'group',
    children: [
        {
            id: 'security',
            title: 'menu-items.security.dashboard',
            type: 'item',
            url: '/cosmos-ui/security',
            icon: SafetyCertificateOutlined,
            breadcrumbs: false,
            permission: PERM_ADMIN_READ
        },
        securityAudit,
        {
            // plan 56: the VPN
            id: 'vpn',
            title: 'menu-items.security.vpn',
            type: 'item',
            url: '/cosmos-ui/vpn',
            icon: GlobalOutlined,
            breadcrumbs: false,
            permission: PERM_ADMIN_READ
        },
    ],
};

export default security;
