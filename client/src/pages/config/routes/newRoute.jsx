// material-ui
import { AppstoreAddOutlined, PlusCircleOutlined, ReloadOutlined, SearchOutlined, SettingOutlined } from '@ant-design/icons';
import { Alert, Badge, Button, Card, Checkbox, Chip, CircularProgress, Dialog, DialogActions, DialogContent, DialogContentText, DialogTitle, Divider, Input, InputAdornment, TextField, Tooltip, Typography } from '@mui/material';
import Grid2 from '@mui/material/Grid';
import { Stack } from '@mui/system';
import { useEffect, useRef, useState } from 'react';
import Paper from '@mui/material/Paper';
import { styled } from '@mui/material/styles';

import * as API from '../../../api';
import RouteManagement from '../../config/routes/routeman';
import { ValidateRoute, getFaviconURL, sanitizeRoute } from '../../../utils/routes';
import HostChip from '../../../components/hostChip';
import { useTranslation } from 'react-i18next';
import { keepOnBackdrop } from '../../../components/formHelpers'; // Fork addition


const NewRouteCreate = ({ openNewModal, setOpenNewModal, config }) => {
  const { t } = useTranslation();
  const [submitErrors, setSubmitErrors] = useState([]);
  // Fork addition (plan 60): what the form refuses that ValidateRoute cannot see; a refusal shown under
  // the buttons goes as soon as the form no longer has it
  const [forkErrors, setForkErrors] = useState([]);
  const forkErrorsSeen = useRef([]);
  const onForkErrors = (next) => {
    const before = forkErrorsSeen.current;
    if (before.join('\n') === next.join('\n')) {
      return;
    }
    forkErrorsSeen.current = next;
    setForkErrors(next);
    setSubmitErrors((shown) => (shown || []).filter((err) => !before.includes(err)));
  };
  const [newRoute, setNewRoute] = useState(null);

  function addRoute() {
    return API.config.addRoute(newRoute).then((res) => {
      setOpenNewModal(false);
    });
  }

  const routes = config.HTTPConfig.ProxyConfig.Routes || [];

  return <>
  {/* Fork addition: a click beside the form does not close it */}
  <Dialog open={openNewModal} onClose={keepOnBackdrop(() => setOpenNewModal(false))} fullWidth maxWidth="sm">
    <DialogTitle>{t('mgmt.urls.edit.newUrlTitle')}</DialogTitle>
        {openNewModal && <>
        <DialogContent>
            <DialogContentText>
              <Stack spacing={2}>
                <div>
                    <RouteManagement
                      routeConfig={{
                        Target: "",
                        Mode: "SERVAPP",
                        Name: "New Route",
                        Description: "New Route",
                        UseHost: false,
                        Host: "",
                        UsePathPrefix: false,
                        PathPrefix: '',
                        CORSOrigin: '',
                        StripPathPrefix: false,
                        AuthEnabled: false,
                        Timeout: 14400000,
                        ThrottlePerMinute: 10000,
                        BlockCommonBots: true,
                        SmartShield: {
                          Enabled: true,
                        }
                      }} 
                      routeNames={routes.map((r) => r.Name)}
                      setRouteConfig={(_newRoute) => {
                        setNewRoute(sanitizeRoute(_newRoute));
                      }}
                      up={() => {}}
                      down={() => {}}
                      deleteRoute={() => {}}
                      noControls
                      config={config}
                      showErrors={submitErrors.length > 0 && submitErrors /* Fork addition: errors next to their fields */}
                      onForkErrors={onForkErrors /* Fork addition (plan 60) */}
                    />
                </div>
              </Stack>
            </DialogContentText>
        </DialogContent>
        <DialogActions>
            {submitErrors && submitErrors.length > 0 && <Stack spacing={2} direction={"column"}>
              <Alert severity="error">{submitErrors.map((err) => {
                  return <div>{err}</div>
                })}</Alert>
            </Stack>}
            <Button onClick={() => setOpenNewModal(false)}>{t('global.cancelAction')}</Button>
            <Button onClick={() => {
              let errors = [...forkErrors, ...(ValidateRoute(newRoute, config, t) || [])]; // Fork addition (plan 60): forkErrors
              if (errors && errors.length > 0) {
                setSubmitErrors(errors);
              } else {
                setSubmitErrors([]);
                addRoute();
              }
              
            }}>{t('global.confirmAction')}</Button>
        </DialogActions>
    </>}
  </Dialog>
  </>;
}

export default NewRouteCreate;