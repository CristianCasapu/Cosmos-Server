import { Link } from 'react-router';
import i18next from 'i18next'; // Fork addition
import { hostCheckText } from '../../utils/hostCheck'; // Fork addition
import * as Yup from 'yup';
import { Trans, useTranslation } from 'react-i18next';

// material-ui
import { Alert, Button, Checkbox, CircularProgress, FormControl, FormHelperText, Grid, Stack, Tooltip, Typography } from '@mui/material';

// ant-ui icons
import { CheckCircleOutlined, LeftOutlined, QuestionCircleFilled, QuestionCircleOutlined, RightOutlined } from '@ant-design/icons';

// project import
import AuthWrapper from '../authentication/AuthWrapper';
import { useEffect, useState } from 'react';

import * as API from '../../api';
import { Formik } from 'formik';
import { CosmosCheckbox, CosmosInputPassword, CosmosInputText, CosmosSelect } from '../config/users/formShortcuts';
import AnimateButton from '../../components/@extended/AnimateButton';
import { Box } from '@mui/system';
import { isDomain, redirectTo, redirectToLocal } from '../../utils/indexs';
import { DnsChallengeComp } from '../../utils/dns-challenge-comp';
import { LanguagesSelect } from '../../layout/MainLayout/Drawer/languages';
import UploadButtons from '../../components/fileUpload';
import { usePaidVisibility } from '../../components/paidVisibility'; // Fork addition: joining a cluster needs a licence (Constellation)
import SetupCodeGate from './setupCodeGate'; // Fork addition: the one-time setup code comes first
import { forgetSetupCode, heldSetupCode, setupCodeAnswer, SETUP_REFUSED_EVENT } from '../../utils/setupCode'; // Fork addition
import { profileProposals, sayProfileText, BOX_TITLE, FORWARD_TEXT, UPNP_LABEL, PROPOSED_TEXT } from '../../utils/serverProfile'; // Fork addition (plan 54): proposals from install.sh's answers
// ================================|| LOGIN ||================================ //

const debounce = (func, wait) => {
    let timeout;
    return function (...args) {
      const context = this;
      clearTimeout(timeout);
      timeout = setTimeout(() => func.apply(context, args), wait);
    };
  };
  
  const checkHost = debounce((host, setHostError, setHostIp) => {
    if(isDomain(host)) {
      API.getDNS(host).then((data) => {
        setHostError(null)
        setHostIp(data.data)
      }).catch((err) => {
        setHostError(i18next.t(...hostCheckText(host, err.message))) // Fork addition: in plain words, not the resolver's error
        setHostIp(null)
      });
    } else {
        setHostError(null);
        setHostIp(null);
    }
  }, 500)

const hostnameIsDomainReg = /^((?!localhost|\d+\.\d+\.\d+\.\d+)[a-zA-Z0-9\-]{1,63}\.)+[a-zA-Z]{2,63}$/
// bare "host" or "host:port", same rule as the server: no scheme, path or trailing slash
const hostnameSyntaxReg = /^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*(:\d{1,5})?$/

const NewInstall = () => {
    const { t } = useTranslation();
    const [activeStep, setActiveStep] = useState(0);
    const [codeAccepted, setCodeAccepted] = useState(() => Boolean(heldSetupCode())); // Fork addition: see setupCodeGate.jsx
    // Fork addition: a refused code (wrong, or the server made a new one) brings the code screen back, saying why
    const [codeRefusal, setCodeRefusal] = useState(null);
    useEffect(() => {
        const refused = (event) => {
            const detail = (event && event.detail) || {};
            setCodeRefusal(setupCodeAnswer(detail.status, detail.code));
            setCodeAccepted(false);
        };
        window.addEventListener(SETUP_REFUSED_EVENT, refused);
        return () => window.removeEventListener(SETUP_REFUSED_EVENT, refused);
    }, []);
    const [status, setStatus] = useState(null);
    // Fork addition (plan 54): what install.sh was told, read once the setup code is accepted
    const [proposals, setProposals] = useState(null);
    // the two boxes of the HTTPS step that are shown only for some modes: a hidden one is not sent
    const httpLocalShown = (v) => v.HTTPSCertificateMode != "" && (v.HTTPSCertificateMode != "DISABLED" || isDomain(v.Hostname));
    const upnpShown = (v) => Boolean(proposals && proposals.offerUPnP && v.HTTPSCertificateMode != "" && v.HTTPSCertificateMode != "DISABLED"); // the router forwards HTTPS only
    useEffect(() => {
        if (!codeAccepted) return;
        API.getServerProfile().then((p) => setProposals(profileProposals(p)));
    }, [codeAccepted]);
    const [counter, setCounter] = useState(0);
    let [hostname, setHostname] = useState('');
    const [hostError, setHostError] = useState(null);
    const [hostIp, setHostIp] = useState(null);
    const [cleanInstall, setCleanInstall] = useState(true);
    // Fork addition: the cluster join (Constellation, paid) is shown only once the status is known and paid features are not hidden
    const paidVisibility = usePaidVisibility();
    const showJoin = paidVisibility.offerMode !== 'none' && !paidVisibility.hidePaid;
    const [joinFile, setJoinFile] = useState(null);
    const [joinHostname, setJoinHostname] = useState('');
    const [joinError, setJoinError] = useState(null);
    const [joining, setJoining] = useState(false);

    // a server added to a cluster takes everything from it: the constellation file is the whole setup
    const readJoinFile = (event) => {
        const file = event.target.files[0];
        if (!file) return;
        const reader = new FileReader();
        reader.onload = (e) => {
            setJoinError(null);
            setJoinFile(e.target.result);
            API.setupJoin({ constellationConfig: e.target.result, preview: true })
                .then((res) => setJoinHostname(res.data.hostname))
                .catch(() => setJoinHostname(''));
        };
        reader.readAsText(file);
    };

    const join = () => {
        setJoining(true);
        setJoinError(null);
        API.setupJoin({ constellationConfig: joinFile, hostname: joinHostname, cleanInstall }).then((res) => {
            const target = res.data.hostname;
            setTimeout(() => {
                redirectTo((isDomain(target.split(':')[0]) ? "https://" : "http://") + target + "/cosmos-ui/login");
            }, 4000);
        }).catch((err) => {
            setJoining(false);
            setJoinError(err.message);
        });
    };

    const refreshStatus = async () => {
        try {
            const res = await API.getStatus()
            setStatus(res.data);
        } catch(error) {
            if(error.status == 401)
            redirectToLocal("/cosmos-ui/login");
        }
        if (typeof status !== 'undefined') {
            setTimeout(() => {
                setCounter(counter + 1);
            }, 2500);
        }
    }

    useEffect(() => {
        refreshStatus();
    }, [counter]);

    const getHTTPSOptions = (hostname) => {
        if(!hostname) {
            return [["", t('auth.hostnameInput')]];
        }

        if(hostname.match(hostnameIsDomainReg) && !hostname.endsWith('.local')) {
            return [
                ["", t('mgmt.config.security.encryption.httpsCertSelection.httpsCertSelection')],
                ["SELFSIGNED", t('mgmt.config.security.encryption.httpsCertSelection.sslSelfSignedChoice')],
                ["PROVIDED", t('mgmt.config.security.encryption.httpsCertSelection.sslProvidedChoice')],
                ["LETSENCRYPT", t('mgmt.config.security.encryption.httpsCertSelection.sslLetsEncryptChoice')],
                ["DISABLED", t('mgmt.config.security.encryption.httpsCertSelection.sslDisabledChoice')],
            ]
        } else {
            return [
                ["", t('mgmt.config.security.encryption.httpsCertSelection.httpsCertSelection')],
                ["SELFSIGNED", t('mgmt.config.security.encryption.httpsCertSelection.sslSelfSignedChoice')],
                ["PROVIDED", t('mgmt.config.security.encryption.httpsCertSelection.sslProvidedChoice')],
                ["DISABLED", t('mgmt.config.security.encryption.httpsCertSelection.sslDisabledChoice')],
            ]
        }
    }

    const steps = [
        {
            label: t('newInstall.welcomeTitle'),
            component: <div>
                <span style={{margin: '5px'}}><LanguagesSelect /></span> {t('newInstall.welcomeText')}
                <br /><br />
                {/* Fork addition: the sentence is the checkbox's label and stays beside it (it wrapped under it) */}
                <label style={{ display: 'flex', alignItems: 'flex-start', gap: 4, cursor: 'pointer' }}>
                    <Checkbox checked={cleanInstall} onChange={(e) => setCleanInstall(e.target.checked)} sx={{ mt: -1 }} /><span>{t('newInstall.cleanInstallCheckbox')}</span>
                </label>
                <br /><br />
                {showJoin && /* Fork addition: hidden without a licence, see showJoin */ <Stack spacing={2} style={{marginBottom: '20px'}} data-fork-join-cluster>
                    <div>{t('newInstall.join.text')}</div>
                    <UploadButtons
                        accept=".yml,.yaml"
                        variant="outlined"
                        label={t('newInstall.join.upload')}
                        OnChange={readJoinFile}
                    />
                    {joinFile && <>
                        <CosmosInputText
                            label={t('newInstall.join.hostname')}
                            name="joinHostname"
                            value={joinHostname}
                            onChange={(e) => setJoinHostname(e.target.value)}
                        />
                        {joinHostname && !hostnameSyntaxReg.test(joinHostname) && <Alert severity="error">{t('newInstall.join.hostnameInvalid')}</Alert>}
                        {joinError && <Alert severity="error">{joinError}</Alert>}
                        <Button variant="contained" disabled={joining || !hostnameSyntaxReg.test(joinHostname)} onClick={join}>
                            {joining ? t('newInstall.join.joining') : t('newInstall.join.action')}
                        </Button>
                    </>}
                </Stack>}
                {/* Fork addition: a link styled as a button (one Tab stop; it was a button inside a link) */}
                <Button component="a" target='_blank' rel="noopener noreferrer" href="https://cosmos-cloud.io/doc/2%20setup" variant="outlined" color="inherit" startIcon={<QuestionCircleOutlined />}>
                    {t('newInstall.linkToDocs')}
                </Button>
            </div>,
            nextButtonLabel: () => {
                return 'Start';
            }
        },
        {
            label: t('newInstall.dockerTitle'),
            component: <Stack item xs={12} spacing={2}>
                <div>
                    <QuestionCircleOutlined /> {t('newInstall.whatIsCosmos')}
                </div>
                {status && (status.docker ? 
                <Alert severity="success">
                    {t('newInstall.dockerAvail')}
                </Alert> :
                <Alert severity="error"><Trans i18nKey="newInstall.dockerNotConnected" />
                </Alert>)}
                {(status && status.docker) ? (
                    <div>
                        <center>
                            <CheckCircleOutlined 
                                style={{ fontSize: '30px', color: '#52c41a' }}
                            />
                        </center>
                    </div>
                ) : (<><div>
                    {t('newInstall.dockerChecking')}
                </div>
                <div>
                    <center><CircularProgress color="inherit" /></center>
                </div></>)}
            </Stack>,
            nextButtonLabel: () => {
                return status && status.docker ? t('global.next') : t('newInstall.skipAction');
            }
        },
        {
            label: t('newInstall.httpsTitle'),
            component: (<Stack item xs={12} spacing={2}>
            <QuestionCircleOutlined /> <Trans i18nKey="newInstall.httpsText" />
            <Alert severity="info">
                <Trans i18nKey="newInstall.localDomains" />
            </Alert>
            {proposals && /* Fork addition (plan 54): the installation's answers and what follows from them */ (
            <Alert severity="info" data-fork-server-profile>
                <Typography variant="h6">{sayProfileText(t, BOX_TITLE)}</Typography>
                <ul style={{ margin: '4px 0', paddingLeft: '20px' }}>
                    {proposals.facts.map((f) => <li key={f[0]}>{sayProfileText(t, f)}</li>)}
                </ul>
            </Alert>)}
            {proposals && proposals.notes.map((n) => <Alert key={n.text[0]} severity={n.severity} data-fork-profile-note={n.text[0]}>{sayProfileText(t, n.text)}</Alert>)}
            {proposals && proposals.forward && <Alert severity="warning" data-fork-profile-forward>{sayProfileText(t, [FORWARD_TEXT[0], FORWARD_TEXT[1], { lan: proposals.forward.lan, https: String(proposals.forward.https), http: String(proposals.forward.http) }])}</Alert>}
            <div>
            <Formik
                key={proposals ? 'profile' : 'none' /* Fork addition: the proposals are the starting values */}
                initialValues={{
                    SSLEmail: "",
                    TLSKey: "",
                    TLSCert: "",
                    Hostname: window.location.href.includes('setup-cosmos.local') ? "cosmos.local" : window.location.hostname,
                    HTTPSCertificateMode: "SELFSIGNED",
                    UseWildcardCertificate: false,
                    DNSChallengeProvider: '',
                    DNSChallengeConfig: {},
                    allowHTTPLocalIPAccess: Boolean(proposals && proposals.values.allowHTTPLocalIPAccess), // Fork addition: proposed at home (plan 54)
                    forkUPnP: Boolean(proposals && proposals.values.forkUPnP), // Fork addition: the router's forward (plan 54)
                    __success: false,
                }}
                validationSchema={Yup.object().shape({
                        SSLEmail: Yup.string().when('HTTPSCertificateMode', {
                            is: "LETSENCRYPT",
                            then: (schema) => schema.email().required(),
                            otherwise: (schema) => schema.email(),
                        }),
                        TLSKey: Yup.string().when('HTTPSCertificateMode', {
                            is: "PROVIDED",
                            then: (schema) => schema.required(),
                        }),
                        TLSCert: Yup.string().when('HTTPSCertificateMode', {
                            is: "PROVIDED",
                            then: (schema) => schema.required(),
                        }),
                        Hostname: Yup.string().when('HTTPSCertificateMode', {
                            is: "LETSENCRYPT",
                            then: (schema) => schema.required().matches(hostnameIsDomainReg, t('newInstall.letsEncryptChoiceOnlyfqdnValidation')),
                            otherwise: (schema) => schema.required()
                        }),
                })}
                onSubmit={async (values, { setErrors, setStatus, setSubmitting }) => {
                    try {
                        setSubmitting(true);
                        const res = await API.newInstall({
                            step: "3",
                            HTTPSCertificateMode: values.HTTPSCertificateMode,
                            SSLEmail: values.SSLEmail,
                            UseWildcardCertificate: values.UseWildcardCertificate,
                            TLSKey: values.HTTPSCertificateMode === "PROVIDED" ? values.TLSKey : '',
                            TLSCert: values.HTTPSCertificateMode === "PROVIDED" ? values.TLSCert : '',
                            Hostname: values.Hostname,
                            DNSChallengeProvider: values.DNSChallengeProvider,
                            DNSChallengeConfig: values.DNSChallengeConfig,
                            allowHTTPLocalIPAccess: httpLocalShown(values) ? values.allowHTTPLocalIPAccess : false, // Fork addition (plan 54): a hidden box is never sent ticked
                            ...(upnpShown(values) ? { forkUPnP: values.forkUPnP } : {}), // Fork addition (plan 54)
                        });
                        if(res.status == "OK") {
                            setStatus({ success: true });
                            setHostname((values.HTTPSCertificateMode == "DISABLED" ? "http://" : "https://") + values.Hostname);
                            setActiveStep(3);
                        }
                        return res;
                    } catch (error) {
                        setStatus({ success: false });
                        setErrors({ submit: t('newInstall.checkInputValidation') });
                        setSubmitting(false);
                    }
                }}>
                {(formik) => (
                    <form noValidate onSubmit={formik.handleSubmit}>
                        <Stack item xs={12} spacing={2}>
                        <CosmosInputText
                            name="Hostname"
                            label={t('newInstall.hostnameInput.hostnameLabel')}
                            placeholder={t('newInstall.hostnameInput.hostnamePlaceholder')}
                            formik={formik}
                            onChange={(e) => {
                              checkHost(e.target.value, setHostError, setHostIp);
                            }}
                        />
                        
                        {formik.values.Hostname && formik.values.Hostname == "localhost" && (
                            <Alert severity="warning">
                            <Trans i18nKey="newInstall.warnLocalhost" />
                        </Alert>)}

                        {formik.values.Hostname && ((formik.values.Hostname.match(hostnameIsDomainReg) && !formik.values.Hostname.endsWith('.local')) ? 
                            <Alert severity="info">
                                <Trans i18nKey="newInstall.fqdnAutoLetsEncryptInfo" />
                            </Alert>
                            :
                            <Alert severity="info">
                                <Trans i18nKey="newInstall.localAutoSelfSignedInfo" />
                            </Alert>)
                        }
                        <CosmosSelect
                            name="HTTPSCertificateMode"
                            label={t('auth.selectHTTPSMode')}
                            formik={formik}
                            options={getHTTPSOptions(formik.values.Hostname && formik.values.Hostname)}
                        />
                        {formik.values.HTTPSCertificateMode === "LETSENCRYPT" && (
                            <>
                            <Alert severity="warning"><Trans i18nKey="newInstall.LetsEncrypt.cloudflareWarning" /> </Alert>
                            <CosmosInputText
                                name="SSLEmail"
                                label={t('newInstall.sslEmailInput.sslEmailLabel')}
                                placeholder={"email@domain.com"}
                                formik={formik}
                            />
                            {formik.values.DNSChallengeProvider && formik.values.DNSChallengeProvider != '' && (
                                <Alert severity="info"><Trans i18nKey="newInstall.LetsEncrypt.dnsChallengeInfo"/></Alert>
                            )}
                            <DnsChallengeComp 
                                label={t('mgmt.config.security.encryption.sslLetsEncryptDnsSelection.sslLetsEncryptDnsLabel')}
                                name="DNSChallengeProvider"
                                configName="DNSChallengeConfig"
                                formik={formik}
                            />
                            </>
                        )}
                        {formik.values.HTTPSCertificateMode === "PROVIDED" && (
                            <>
                                <CosmosInputText
                                    multiline
                                    name="TLSKey"
                                    label={t('newInstall.privCertInput.privCertLabel')}
                                    placeholder="-----BEGIN RSA PRIVATE KEY-----\nQCdYIUkYi...."
                                    formik={formik}
                                    />
                                <CosmosInputText
                                    multiline
                                    name="TLSCert"
                                    label={t('newInstall.pubCertInput.pubCertLabel')}
                                    placeholder="-----BEGIN CERTIFICATE-----\nMIIEowIBwIBAA...."
                                    formik={formik}
                                />
                            </>
                        )}
                        
                        {hostError && <Grid size={{ xs: 12 }}>
                          <Alert severity='warning' /* Fork addition: a warning with its own icon (color alone showed the success icon); the setup goes on */>{hostError}</Alert>
                        </Grid>}
                        {hostIp && <Grid size={{ xs: 12 }}>
                            <Alert severity='info' /* Fork addition */><Trans i18nKey="newInstall.hostnamePointsToInfo" values={{hostIp: hostIp}} /></Alert>
                        </Grid>}

                        {formik.values.HTTPSCertificateMode === "LETSENCRYPT" && formik.values.UseWildcardCertificate && (!formik.values.DNSChallengeProvider || formik.values.DNSChallengeProvider == '') && (
                            <Alert severity="error">
                                {t('newInstall.wildcardLetsEncryptError')}
                            </Alert>
                        )}
                        
                        {(formik.values.HTTPSCertificateMode === "LETSENCRYPT" || formik.values.HTTPSCertificateMode === "SELFSIGNED") && formik.values.Hostname && formik.values.Hostname.match(hostnameIsDomainReg) && (!formik.values.Hostname.endsWith('.local')) && (
                        <CosmosCheckbox
                            label={t('newInstall.wildcardLetsEncryptCheckbox.wildcardLetsEncryptLabel') + (formik.values.Hostname ||  "")}
                            name="UseWildcardCertificate"
                            formik={formik}
                        />)}
                        
                        
                        {httpLocalShown(formik.values) ? (
                        <Grid size={{ xs: 12 }}>
                        <CosmosCheckbox 
                            label={<span>{t('mgmt.config.http.allowInsecureLocalAccessCheckbox.allowInsecureLocalAccessLabel')} &nbsp;
                            <Tooltip title={<span style={{fontSize:'110%'}}><Trans i18nKey="mgmt.config.http.allowInsecureLocalAccessCheckbox.allowInsecureLocalAccessTooltip" /></span>}>
                                <QuestionCircleOutlined size={'large'} />
                            </Tooltip></span>}
                            name="allowHTTPLocalIPAccess"
                            formik={formik}
                        />
                        {proposals && proposals.values.allowHTTPLocalIPAccess && <FormHelperText data-fork-profile-proposed-http>{sayProfileText(t, PROPOSED_TEXT)}</FormHelperText>}
                        {formik.values.allowHTTPLocalIPAccess && <Alert severity="warning"><Trans i18nKey="mgmt.config.http.allowInsecureLocalAccessCheckbox.allowInsecureLocalAccessWarning" /></Alert>}
                        </Grid>) : ""}

                        {upnpShown(formik.values) && /* Fork addition (plan 54) */ (
                        <Grid size={{ xs: 12 }} data-fork-profile-upnp>
                        <CosmosCheckbox
                            label={sayProfileText(t, [UPNP_LABEL[0], UPNP_LABEL[1], { port: String(proposals.httpsPort) }])}
                            name="forkUPnP"
                            formik={formik}
                        />
                        <FormHelperText>{sayProfileText(t, PROPOSED_TEXT)}</FormHelperText>
                        </Grid>)}

                        {formik.errors.submit && (
                          <Grid size={{ xs: 12 }}>
                            <FormHelperText error>{formik.errors.submit}</FormHelperText>
                          </Grid>
                        )}

                        <AnimateButton>
                            <Button
                                type="submit"
                                variant="contained"
                                color="primary"
                                disabled={formik.isSubmitting || !formik.isValid}
                                fullWidth>
                                {formik.isSubmitting ? t('newInstall.loading') : (
                                    formik.values.HTTPSCertificateMode === "DISABLE" ? t('newInstall.usermgmt.disableButton') : t('global.update')
                                )}
                            </Button>
                        </AnimateButton>
                        </Stack>
                    </form>
                )}
            </Formik>
            </div>
            </Stack>),
            nextButtonLabel: () => {
                return (status && status.hostname != '0.0.0.0') ? t('global.next') : '';
            }
        },
        {
            label: t('newInstall.adminAccountTitle'),
            component: <div>
                <Stack item xs={12} spacing={2}>
                <div>
                    <QuestionCircleOutlined /> {t('newInstall.adminAccountText')}
                </div>
                <Formik
                    initialValues={{
                        nickname: '',
                        password: '',
                        confirmPassword: '',
                        email: '',
                    }}
                    validationSchema={Yup.object().shape({
                        // nickname cant be admin or root
                        nickname: Yup.string().required(t('global.nicknameRequiredValidation')).min(3).max(32)
                        .matches(/^(?!admin|root).*$/, t('newInstall.setupUser.nicknameRootAdminNotAllowedValidation')),
                        password: Yup.string().required(t('auth.pwdRequired')).min(8).max(128).matches(/^(?=.*[a-z])(?=.*[A-Z])(?=.*[0-9])(?=.*[~!@#$%\^&\*\(\)_\+=\-\{\[\}\]:;"'<,>\/])(?=.{9,})/, 'Password must contain 9 characters: at least 1 lowercase, 1 uppercase, 1 number, and 1 special character'),
                        email: Yup.string().email(t('global.emailInvalidValidation')).max(255),
                        confirmPassword: Yup.string().oneOf([Yup.ref('password'), null], t('newInstall.setupUser.passwordMustMatchValidation')),
                    })}
                    onSubmit={async (values, { setErrors, setStatus, setSubmitting }) => {
                        setSubmitting(true);
                        return await API.newInstall({
                            step: "4",
                            nickname: values.nickname,
                            password: values.password,
                            email: values.email,
                        }).then((res) => {
                            setStatus({ success: true });
                            setActiveStep(4);
                        }).catch((error) => {
                            setStatus({ success: false });
                            setErrors({ submit: error.message });
                            setSubmitting(false);
                        });
                    }}>
                    {(formik) => (
                        <form noValidate onSubmit={formik.handleSubmit}>
                            <Stack item xs={12} spacing={2}>
                            <CosmosInputText
                                name="nickname"
                                label={t('global.nicknameLabel')}
                                placeholder={t('global.nicknameLabel')}
                                formik={formik}
                            />
                            <CosmosInputText
                                name="email"
                                label="Email"
                                placeholder="Email (optional)"
                                formik={formik}
                                type="email"
                            />
                            <CosmosInputPassword
                                name="password"
                                label={t('auth.pwd')}
                                placeholder={t('auth.pwd')}
                                formik={formik}
                                type="password"
                            />
                            <CosmosInputText
                                name="confirmPassword"
                                label={t('auth.confirmPassword')}
                                placeholder={t('auth.pwd')}
                                formik={formik}
                                type="password"
                            />
                            {formik.errors.submit && (
                                <Grid size={{ xs: 12 }}>
                                    <FormHelperText error>{formik.errors.submit}</FormHelperText>
                                </Grid>
                            )}
                            <AnimateButton>
                                <Button
                                    type="submit"
                                    variant="contained"
                                    color="primary"
                                    disabled={formik.isSubmitting || !formik.isValid}
                                    fullWidth>
                                    {formik.isSubmitting ? t('newInstall.loading') : t('global.createAction')}
                                </Button>
                            </AnimateButton>
                            </Stack>
                        </form>
                    )}
                </Formik>
                </Stack>
            </div>,
            nextButtonLabel: () => {
                return '';
            }
        },
        {
            label: t('newInstall.finishTitle'),
            component: <div><Trans i18nKey="newInstall.finishText" components={[<a target="_blank" rel="noopener noreferrer" href="https://discord.gg/PwMWwsrwHA"></a>]} /></div>,
            nextButtonLabel: () => {
                return t('newInstall.applyRestartAction');
            }
        }
    ];

    if (!codeAccepted) return <AuthWrapper><SetupCodeGate key={codeRefusal ? codeRefusal[0] + codeRefusal[1] : 'first'} reason={codeRefusal} configFolder={status && status.ConfigFolder} onAccepted={() => { setCodeRefusal(null); setCodeAccepted(true); }} /></AuthWrapper>; // Fork addition

    return <AuthWrapper>
        <Grid container spacing={3}>
            <Grid size={{ xs: 12 }}>
                <Stack direction="row" sx={{ justifyContent: 'space-between', alignItems: 'baseline', mb: { xs: -0.5, sm: 0.5 } }}>
                    <Typography variant="h3">{steps[activeStep].label}</Typography>
                </Stack>
            </Grid>
            <Grid size={{ xs: 12 }} spacing={2}>
                {steps[activeStep].component}

                {/*JSON.stringify(status)*/}
                
                <br />
                <Stack direction="row" spacing={2} sx={{ '& > *': { flex: '1 1 0', minWidth: 0 } }}>{/* Fork addition: equal widths (was flexGrow: their text decided) */}
                    <Button 
                        variant="contained"
                        startIcon={<LeftOutlined />}
                        onClick={() => {
                            setActiveStep(activeStep - 1)
                        }}
                        disabled={activeStep <= 0}
                    >{t('global.backAction')}</Button>

                    <Button 
                        variant="contained"
                        endIcon={<RightOutlined />}
                        disabled={steps[activeStep].nextButtonLabel() == ''}
                        onClick={() => {
                            if(activeStep == 0 && cleanInstall) {
                                API.newInstall({
                                    step: "-1",
                                }).then((res) => {
                                    refreshStatus()
                                });
                            }

                            if(activeStep >= steps.length - 1) {
                                API.newInstall({
                                    step: "5",
                                }).finally(forgetSetupCode) // Fork addition: the code has served
                                setTimeout(() => {
                                    redirectTo(hostname + "/cosmos-ui/login");
                                }, 500);
                            } else {
                                setActiveStep(activeStep + 1)
                            }
                        }}
                    >{
                        steps[activeStep].nextButtonLabel() ? 
                            steps[activeStep].nextButtonLabel() :
                            t('global.next')
                    }</Button>
                </Stack>
            </Grid>
        </Grid>
    </AuthWrapper>
};

export default NewInstall;
