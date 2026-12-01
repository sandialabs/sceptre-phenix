% for cfg in configs:
  <%
    if cfg.get('parent', None):
        opts = '--broker {} --local_interface {}'.format(cfg['parent'], cfg['endpoint'])
    else:
        opts = '--web --http_server_args="--http_port=8080 --external"'
        if cfg.get('subs', 0):
            opts += ' --subbrokers {}'.format(cfg['subs'])
    if flags['dynamic']:
        opts += ' --dynamic'
    # released HELICS has no such option and its broker will not start with it
    if flags['disconnect']:
        opts += ' $(helics_broker --help 2>&1 | grep -q -e --disconnect_on_lost_connection && echo --disconnect_on_lost_connection)'
  %>\
helics_broker \
  --name ${cfg['name']} \
  ${opts} \
  -f${cfg['feds']} \
  --ipv4 \
  --loglevel ${cfg['log-level']} \
  --logfile ${cfg['log-file']} \
  --autorestart &

% endfor
