<%!
import json


def body_value(value):
    # the body is a single-quoted shell string, so "'" goes in as a JSON escape
    return json.dumps(value).replace("'", "\\u0027")
%>
key=$(cat /opt/caldera/conf/default.yml | grep api_key_red | cut -d' ' -f2)

curl -X POST -H 'Content-Type: application/json' -H 'Accept: application/json' -H "KEY: $key" http://localhost:8888/api/v2/operations -d '{
  "name": ${body_value(op['name'])},
  "auto_close": true,
  "adversary": {
    "adversary_id": ${body_value(op['adversary'])}
  },
  "planner": {
    "id": ${body_value(op['planner'])}
  },
  "source": {
    "id": ${body_value(op['facts'])}
  }
}'
