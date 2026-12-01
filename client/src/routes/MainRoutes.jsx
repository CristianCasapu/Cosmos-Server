// project import
import MainLayout from '../layout/MainLayout';
import logo from '../assets/images/icons/logo2.png';
import { Navigate } from 'react-router';
import UserManagement from '../pages/config/users/usermanagement';
import ConfigManagement from '../pages/config';
import ProxyManagement from '../pages/config/users/proxyman';
import ServAppsIndex from '../pages/servapps/';
import RouteConfigPage from '../pages/config/routeConfigPage';
import HomePage from '../pages/home';
import ContainerIndex from '../pages/servapps/containers';
import NewDockerServiceForm from '../pages/servapps/containers/newServiceForm';
import OpenIdList from '../pages/openid/openid-list';
import MarketPage from '../pages/market/listing';
import ConstellationIndex  from '../pages/constellation';
import proFeatures from '../pro';
import { ProRoute } from '../components/proPage';
import { PaidRoute } from '../components/paidVisibility'; // Fork addition
import StorageIndex from '../pages/storage';
import DashboardDefault from '../pages/dashboard';
import { CronManager } from '../pages/cron/jobsManage';
import PrivateRoute from '../PrivateRoute';
import TrustPage from '../pages/config/trust';
import AllBackupsIndex from '../pages/backups';
import SingleBackupIndex from '../pages/backups/single-backup-index';
import SingleRepoIndex from '../pages/backups/single-repo-index';
import { isDomain } from '../utils/indexs';
import SecurityDashboard from '../pages/security'; // Fork addition: security dashboard
import SecurityAuditPage from '../pages/securityAudit'; // Fork addition: the audit page
import VpnPage from '../pages/vpn'; // Fork addition (plan 56): the VPN
import NotificationsPage from '../pages/notifications'; // Fork addition: the notifications page
import NotificationDetails from '../pages/notifications/details'; // Fork addition: one notification in full
import NotFound from '../pages/extra-pages/notFound'; // Fork addition: unknown addresses
import GuidePage from '../pages/guide'; // Fork addition (plan 50): an app's how-to guide

// ==============================|| MAIN ROUTING ||============================== //

const MainRoutes = {
    path: '/',
    element: <MainLayout />,
    children: [
        {
            path: '/',
            // redirect to /cosmos-ui
            element: <Navigate to="/cosmos-ui/" />
        },
        {
            path: '/cosmos-ui/logo',
            // redirect to /cosmos-ui
            element: <Navigate to={logo} />
        },
        [{
            path: '/cosmos-ui',
            element: <HomePage />
        },
        {
            path: '/cosmos-ui/monitoring',
            element: <DashboardDefault />
        },
        {
            path: '/cosmos-ui/backups',
            element: <PaidRoute><AllBackupsIndex /></PaidRoute> // Fork addition: needs a licence
        },
        {
            path: '/cosmos-ui/backups/:backupName/',
            element: <PaidRoute><SingleBackupIndex /></PaidRoute> // Fork addition: needs a licence
        },
        {
            path: '/cosmos-ui/backups/repo/:backupName/',
            element: <PaidRoute><SingleRepoIndex /></PaidRoute> // Fork addition: needs a licence
        },
        {
            path: '/cosmos-ui/backups/:backupName/:subpath',
            element: <PaidRoute><SingleBackupIndex /></PaidRoute> // Fork addition: needs a licence
        },
        {
            path: '/cosmos-ui/storage',
            element: <StorageIndex />
        },
        {
            path: '/cosmos-ui/constellation',
            element: <ConstellationIndex />
        },
        {
            path: '/cosmos-ui/constellation/*',
            element: <ConstellationIndex />
        },
        {
            path: '/cosmos-ui/deployments',
            element: <ProRoute component={proFeatures.DeploymentsPage} />
        },
        {
            path: '/cosmos-ui/deployments/view/:name',
            element: <ProRoute component={proFeatures.DeploymentPage} />
        },
        {
            path: '/cosmos-ui/deployments/*',
            element: <ProRoute component={proFeatures.DeploymentsPage} />
        },
        {
            path: '/cosmos-ui/functions',
            element: <ProRoute component={proFeatures.FunctionsPage} />
        },
        {
            path: '/cosmos-ui/functions/view/:name',
            element: <ProRoute component={proFeatures.FunctionPage} />
        },
        {
            path: '/cosmos-ui/functions/*',
            element: <ProRoute component={proFeatures.FunctionsPage} />
        },
        {
            path: '/cosmos-ui/ci',
            element: <ProRoute component={proFeatures.CIPage} />
        },
        {
            path: '/cosmos-ui/ci/view/:name/build/:number',
            element: <ProRoute component={proFeatures.CIBuildPage} />
        },
        {
            path: '/cosmos-ui/ci/view/:name/*',
            element: <ProRoute component={proFeatures.CIProjectPage} />
        },
        {
            path: '/cosmos-ui/ci/view/:name',
            element: <ProRoute component={proFeatures.CIProjectPage} />
        },
        {
            path: '/cosmos-ui/ci/*',
            element: <ProRoute component={proFeatures.CIPage} />
        },
        {
            path: '/cosmos-ui/databases',
            element: <ProRoute component={proFeatures.DatabasesPage} />
        },
        {
            path: '/cosmos-ui/databases/view/:name',
            element: <ProRoute component={proFeatures.DatabasePage} />
        },
        {
            path: '/cosmos-ui/databases/*',
            element: <ProRoute component={proFeatures.DatabasesPage} />
        },
        {
            path: '/cosmos-ui/object-storage',
            element: <ProRoute component={proFeatures.ObjectStoragePage} />
        },
        {
            path: '/cosmos-ui/object-storage/view/:name',
            element: <ProRoute component={proFeatures.SeaweedFSInstancePage} />
        },
        {
            path: '/cosmos-ui/object-storage/*',
            element: <ProRoute component={proFeatures.ObjectStoragePage} />
        },
        {
            path: '/cosmos-ui/registries',
            element: <ProRoute component={proFeatures.RegistriesPage} />
        },
        {
            path: '/cosmos-ui/registries/view/:name',
            element: <ProRoute component={proFeatures.RegistryPage} />
        },
        {
            path: '/cosmos-ui/registries/*',
            element: <ProRoute component={proFeatures.RegistriesPage} />
        },
        {
            path: '/cosmos-ui/trust',
            element: <TrustPage />
        },
        {
            path: '/cosmos-ui/servapps',
            element: <ServAppsIndex />
        },
        {
            path: '/cosmos-ui/servapps/stack/:stack',
            element: <ServAppsIndex />
        },
        {
            path: '/cosmos-ui/config-users',
            element: <UserManagement />
        },
        {
            path: '/cosmos-ui/config-users/*',
            element: <UserManagement />
        },
        {
            path: '/cosmos-ui/config-general',
            element: <ConfigManagement />
        },
        {
            path: '/cosmos-ui/config-general/*',
            element: <ConfigManagement />
        },
        {
            path: '/cosmos-ui/servapps/new-service',
            element: <NewDockerServiceForm />
        },
        {
            path: '/cosmos-ui/config-url',
            element: <ProxyManagement />
        },
        {
            path: '/cosmos-ui/config-url/shield',
            element: <ProxyManagement />
        },
        {
            path: '/cosmos-ui/config-url/whitelist',
            element: <ProxyManagement />
        },
        {
            path: '/cosmos-ui/config-url/:routeName',
            element: <RouteConfigPage />,
        },
        {
            path: '/cosmos-ui/servapps/containers/:containerName',
            element: <ContainerIndex />,
        },
        {
            path: '/cosmos-ui/openid-manage',
            element: <OpenIdList />,
        },
        {
            path: '/cosmos-ui/market-listing/',
            element: <MarketPage />
        },
        {
            path: '/cosmos-ui/market-listing/:appStore/:appName',
            element: <MarketPage />
        },
        {
            path: '/cosmos-ui/cron',
            element: <CronManager />
        },
        {
            // Fork addition: security dashboard
            path: '/cosmos-ui/security',
            element: <SecurityDashboard />
        },
        { path: '/cosmos-ui/security-audit', element: <SecurityAuditPage /> }, // Fork addition: the audit page
        { path: '/cosmos-ui/vpn', element: <VpnPage /> }, // Fork addition (plan 56): the VPN
        { path: '/cosmos-ui/vpn/update', element: <VpnPage focus="update" /> }, // Fork addition (plan 58): an update's link
        // Fork addition: the notifications page and one notification in full (by number, or by the reference a Telegram message carries)
        { path: '/cosmos-ui/notifications', element: <NotificationsPage /> },
        { path: '/cosmos-ui/notifications/r/:ref', element: <NotificationDetails /> },
        { path: '/cosmos-ui/notifications/:id', element: <NotificationDetails /> },
        { path: '/cosmos-ui/guide/:app', element: <GuidePage /> }, // Fork addition (plan 50): an app's how-to guide
        { path: '/cosmos-ui/*', element: <NotFound /> }, // Fork addition: any other address under the panel (it gave an empty window)
        ].map(children => ({
            ...children,
            element: PrivateRoute({ children: children.element })
        }))
    ].flat()
};

export default MainRoutes;
