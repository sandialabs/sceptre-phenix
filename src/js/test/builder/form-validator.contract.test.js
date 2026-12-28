import { describe, expect, test } from 'vitest';

import {
  closestBranch,
  createFormValidator,
  errorMessage,
  fieldErrors,
  fieldLabel,
  isGoDuration,
  isIPv4Network,
  itemNoun,
  startCase,
  workingCopyErrors,
} from '@/builder/form-validator.js';
import { builderSchemaV1, schemaForKind } from '@/builder/schema.js';

import { experimentNodeSpec } from './fixtures.js';

const device = schemaForKind(builderSchemaV1, 'device');
const network = schemaForKind(builderSchemaV1, 'switch');

// The ajv errors the Inspector's form reports for `data`.
function errorsFor(schema, data) {
  const validate = createFormValidator().compile(schema);

  validate(data);

  return validate.errors || [];
}

function deviceData({ hostname = 'web01', drives, interfaces = [] } = {}) {
  return {
    hostname,
    spec: {
      type: 'VirtualMachine',
      // Apply copies the device hostname here. The form shows it read-only.
      general: { hostname: 'web01' },
      hardware: {
        os_type: 'linux',
        drives: drives ?? [{ image: 'ubuntu.qc2' }],
      },
      network: { interfaces },
    },
  };
}

describe('field names', () => {
  test('come from schema titles, or the start-cased key', () => {
    expect(startCase('os_type')).toBe('Os Type');
    expect(startCase('useUUID')).toBe('Use UUID');
    expect(fieldLabel(device, 'hostname')).toEqual({
      label: 'Hostname',
      context: '',
    });
    expect(fieldLabel(device, 'spec.hardware.os_type').label).toBe('OS Type');
  });

  test('name the list item a field sits in', () => {
    expect(fieldLabel(device, 'spec.hardware.drives.1.image')).toEqual({
      label: 'Image',
      context: 'Drive 2',
    });
    // A primitive list item is named by its position. miniccc keeps its
    // lowercase.
    expect(fieldLabel(device, 'spec.commands.0')).toEqual({
      label: 'miniccc command 1',
      context: '',
    });
    // Interface fields live in the oneOf branches.
    expect(fieldLabel(device, 'spec.network.interfaces.0.vlan')).toEqual({
      label: 'VLAN',
      context: 'Interface 1',
    });
    // A field that no branch has is named by its key.
    expect(fieldLabel(device, 'spec.network.interfaces.0.new_field')).toEqual({
      label: 'New Field',
      context: 'Interface 1',
    });
  });

  test('singular item nouns keep acronyms', () => {
    expect(itemNoun('Drives')).toBe('drive');
    expect(itemNoun('C2 dependencies')).toBe('C2 dependency');
    expect(itemNoun('Area networks')).toBe('area network');
    // A list without a title.
    expect(itemNoun('')).toBe('item');
  });
});

describe('plain-language errors', () => {
  test('name the field and say what a valid value looks like', () => {
    const [pattern] = errorsFor(device, deviceData({ hostname: 'bad host' }));
    const missing = errorsFor(device, { spec: deviceData().spec }).find(
      (error) => error.keyword === 'required',
    );
    const [range] = errorsFor(network, { name: 'EXP', alias: 99999 });

    expect(errorMessage(pattern, device)).toBe(
      'Hostname cannot contain spaces',
    );
    expect(errorMessage(missing, device)).toBe('Hostname must have a value');
    expect(errorMessage(range, network)).toBe(
      'VLAN Alias must be between 1 and 4094',
    );
  });

  // An outline or a fill is #rrggbb only: the text color on a fill is
  // worked out from it. A network's color still takes any CSS color.
  test('say that an outline or a fill color must be a hex color', () => {
    const colored = (colors) => errorsFor(network, { name: 'EXP', ...colors });

    expect(
      fieldErrors(
        colored({ outlineColor: 'red', fillColor: '#abc' }),
        network,
      ).map((error) => error.message),
    ).toEqual([
      'Outline Color must be a hex color, such as #2f6fbf',
      'Fill Color must be a hex color, such as #2f6fbf',
    ]);
    expect(
      fieldErrors(
        errorsFor(device, { ...deviceData(), fillColor: 'rgb(1, 2, 3)' }),
        device,
      ).map((error) => error.message),
    ).toEqual(['Fill Color must be a hex color, such as #2f6fbf']);

    for (const value of ['#2f6fbf', '#2F6FBF', '']) {
      expect(
        colored({ outlineColor: value, fillColor: value, color: 'red' }),
        value,
      ).toEqual([]);
    }

    // A line style is one of the listed patterns.
    expect(colored({ lineStyle: 'dotted' })).toEqual([]);
    expect(
      fieldErrors(colored({ lineStyle: 'wavy' }), network).map(
        (error) => error.message,
      ),
    ).toEqual(['Line Style must be one of the listed options']);
  });

  // The Inspector bounds the MTU (see SPEC_BOUNDS in schema.js).
  test('say what range a number must be in', () => {
    const iface = { name: 'eth0', type: 'ethernet', proto: 'dhcp', vlan: 'A' };
    const errors = errorsFor(
      device,
      deviceData({ interfaces: [{ ...iface, mtu: -1 }] }),
    );

    expect(fieldErrors(errors, device).map((error) => error.message)).toEqual([
      'Interface 1: MTU must be between 0 and 16000',
    ]);
  });

  // Each row: an ajv error (keyword, params, parent schema) and its message.
  test.each([
    [
      { keyword: 'minLength', params: { limit: 2 } },
      'must be at least 2 characters',
    ],
    [
      { keyword: 'maxLength', params: { limit: 8 } },
      'must be at most 8 characters',
    ],
    // The schema of a newer server may have a pattern or a format of its own.
    [
      { keyword: 'pattern', params: { pattern: '^x' } },
      'is not in the expected format',
    ],
    [{ keyword: 'format', params: { format: 'date' } }, 'must be a valid date'],
    [{ keyword: 'enum' }, 'must be one of the listed options'],
    [
      {
        keyword: 'minimum',
        params: { limit: 1 },
        parentSchema: { minimum: 1 },
      },
      'must be at least 1',
    ],
    [
      {
        keyword: 'exclusiveMinimum',
        params: { limit: 0 },
        parentSchema: { exclusiveMinimum: 0 },
      },
      'must be more than 0',
    ],
    [
      {
        keyword: 'maximum',
        params: { limit: 9 },
        parentSchema: { maximum: 9 },
      },
      'must be at most 9',
    ],
    [
      {
        keyword: 'exclusiveMaximum',
        params: { limit: 9 },
        parentSchema: { exclusiveMaximum: 9 },
      },
      'must be less than 9',
    ],
    [
      { keyword: 'type', params: { type: 'null,integer' } },
      'must be a whole number',
    ],
    [
      { keyword: 'type', params: { type: ['null', 'number'] } },
      'must be a number',
    ],
    [{ keyword: 'type', params: { type: 'null' } }, 'must be null'],
    [
      { keyword: 'minItems', params: { limit: 1 } },
      'must have at least 1 item',
    ],
    [
      { keyword: 'minItems', params: { limit: 2 } },
      'must have at least 2 items',
    ],
    [{ keyword: 'maxItems', params: { limit: 1 } }, 'can have at most 1 item'],
    [{ keyword: 'maxItems', params: { limit: 3 } }, 'can have at most 3 items'],
    [
      { keyword: 'uniqueItems', params: { i: 0, j: 1 } },
      'cannot repeat an item',
    ],
    [
      {
        keyword: 'additionalProperties',
        params: { additionalProperty: 'extra' },
      },
      'has an unknown field: "extra"',
    ],
    [{ keyword: 'oneOf' }, 'does not match any of its kinds'],
    [{ keyword: 'anyOf' }, 'does not match any of its kinds'],
    [{ keyword: 'x-prime', message: 'must be a prime' }, 'must be a prime'],
    [{ keyword: 'x-prime' }, 'is not valid'],
  ])('the error %o says the field %s', (fields, text) => {
    const schema = { properties: { count: { title: 'Count' } } };
    const error = { instancePath: '/count', ...fields };

    expect(errorMessage(error, schema)).toBe(`Count ${text}`);
  });

  test('an error of the whole form names no field', () => {
    const [error] = errorsFor(network, 'EXP');

    expect(errorMessage(error, network)).toBe(
      'This field must be a group of fields',
    );
  });

  // The Inspector checks the text phenix parses (see SPEC_FORMATS in
  // schema.js).
  test('say what a duration, an address and a network look like', () => {
    const { spec } = deviceData();
    const errors = errorsFor(device, {
      ...deviceData(),
      spec: {
        ...spec,
        delay: { timer: '5 minutes' },
        network: {
          ...spec.network,
          routes: [{ destination: '10.0.0.1/24', next: '10.0.0' }],
          ospf: {
            router_id: '1',
            areas: [{ area_id: 0, area_networks: [{ network: '10.1.25.0' }] }],
          },
        },
      },
    });

    expect(fieldErrors(errors, device).map((error) => error.message)).toEqual([
      'Timer must be a duration, such as 30s, 5m or 1h30m',
      'Area 1, Area network 1: Network must be an IPv4 network, with the host part zero, such as 10.0.0.0/24',
      'Router ID must be an IPv4 address, such as 10.0.0.1',
      'Route 1: Destination must be an IPv4 network, with the host part zero, such as 10.0.0.0/24',
      'Route 1: Next Hop must be an IPv4 address, such as 10.0.0.1',
    ]);

    // Go's time.ParseDuration reads these, and IPv4 networks are what
    // net.ParseCIDR reads with no host bits set.
    const reads = (check, texts, expected) =>
      texts.forEach((text) => expect(check(text), text).toBe(expected));

    reads(
      isGoDuration,
      ['0', '-0', '5m', '1h30m', '250ms', '-1.5h', '.5s', '5.s', '2562047h'],
      true,
    );
    reads(isGoDuration, ['1h2m3s4ms5us6ns', '12\u00b5s', '12\u03bcs'], true);
    reads(
      isGoDuration,
      ['', '5', '00', '5 m', ' 5m', '5M', '1d', '.s', '-', '5mh', '1.2.3s'],
      false,
    );
    // More than a Go duration holds.
    reads(isGoDuration, ['2562048h'], false);
    reads(
      isIPv4Network,
      ['10.0.0.0/24', '0.0.0.0/0', '192.168.1.128/25', '255.255.255.255/32'],
      true,
    );
    reads(
      isIPv4Network,
      ['10.0.0.1/24', '10.0.0.0', '10.0.0.0/33', '010.0.0.0/8', '10.0.0/24'],
      false,
    );
    reads(
      isIPv4Network,
      ['fd00::/8', ' 10.0.0.0/24', '256.0.0.0/8', '10.0.0.0/08'],
      false,
    );
  });

  // The summary says what the field shows: of the errors about it, the
  // most relevant (see errorRelevance).
  test('the summary names each field by its label, with its most relevant error', () => {
    const errors = fieldErrors(
      [
        {
          keyword: 'type',
          instancePath: '/hostname',
          params: { type: 'string' },
        },
        {
          keyword: 'minLength',
          instancePath: '/hostname',
          params: { limit: 1 },
        },
      ],
      device,
    );

    expect(errors).toEqual([
      {
        path: 'hostname',
        label: 'Hostname',
        message: 'Hostname cannot be empty',
      },
    ]);
    // An error of any other kind comes last.
    expect(
      fieldErrors(
        [
          { keyword: 'x-prime', instancePath: '/hostname' },
          {
            keyword: 'type',
            instancePath: '/hostname',
            params: { type: 'string' },
          },
        ],
        device,
      ).map((error) => error.message),
    ).toEqual(['Hostname must be text']);
    expect(fieldErrors(undefined, device)).toEqual([]);
  });

  test('the summary has one entry per field, with its list item', () => {
    const errors = errorsFor(
      device,
      deviceData({ hostname: 'bad host', drives: [{ image: '' }] }),
    );

    expect(fieldErrors(errors, device)).toEqual([
      {
        path: 'hostname',
        label: 'Hostname',
        message: 'Hostname cannot contain spaces',
      },
      {
        path: 'spec.hardware.drives.0.image',
        label: 'Image',
        message: 'Drive 1: Image cannot be empty',
      },
    ]);
  });

  // A static interface without address and mask fails all three variants. The
  // summary lists only what the static variant needs (VLAN is optional).
  test('a failed oneOf reports only the closest branch', () => {
    const iface = { name: 'eth0', type: 'ethernet', proto: 'static' };
    const errors = errorsFor(device, deviceData({ interfaces: [iface] }));

    expect(fieldErrors(errors, device).map((error) => error.message)).toEqual([
      'Interface 1: Address must have a value',
      'Interface 1: Mask must have a value',
    ]);

    const branches =
      device.properties.spec.properties.network.properties.interfaces.items
        .oneOf;

    expect(closestBranch(createFormValidator(), branches, iface)).toBe(0);
    expect(
      closestBranch(createFormValidator(), branches, {
        ...iface,
        proto: 'dhcp',
      }),
    ).toBe(1);
    expect(closestBranch(createFormValidator(), branches, undefined)).toBe(
      undefined,
    );
  });

  // ajv names the error of a branch by the definition the branch refers to,
  // so there is no branch to choose: the field says it matches none.
  test('a oneOf without errors of its own branches is one error of the field', () => {
    const disk = (oneOf) => ({
      $defs: { path: { type: 'string', minLength: 3 } },
      properties: { disk: { title: 'Disk', oneOf } },
    });
    const messages = (oneOf, value) => {
      const schema = disk(oneOf);

      return fieldErrors(errorsFor(schema, { disk: value }), schema).map(
        ({ path, label }) => [path, label],
      );
    };

    expect(messages([{ $ref: '#/$defs/path' }], 'a')).toEqual([
      ['disk', 'Disk'],
    ]);
    // Two branches match.
    expect(messages([{ type: 'string' }, { minLength: 1 }], 'a')).toEqual([
      ['disk', 'Disk'],
    ]);
  });
});

// Errors an element already had, on fields an edit leaves alone, do not hold
// the edit back. A phenix experiment's node spec has several.
describe("a network's subnet and gateway", () => {
  const messages = (data) =>
    fieldErrors(errorsFor(network, { name: 'LAN', ...data }), network).map(
      (error) => error.message,
    );

  test('a gateway in the subnet, or either one alone, is valid', () => {
    expect(messages({ subnet: '10.1.0.0/24', gateway: '10.1.0.1' })).toEqual(
      [],
    );
    expect(messages({ subnet: '10.1.0.0/24' })).toEqual([]);
    expect(messages({ gateway: '172.16.0.1' })).toEqual([]);
    expect(messages({ subnet: '192.0.2.7/32', gateway: '192.0.2.7' })).toEqual(
      [],
    );
  });

  test('says what is wrong with each', () => {
    expect(messages({ subnet: '10.1.0.1/24' })).toEqual([
      'Subnet must be an IPv4 network, with the host part zero, such as 10.0.0.0/24',
    ]);
    expect(messages({ gateway: '10.1.0' })).toEqual([
      'Gateway must be an IPv4 address, such as 10.0.0.1',
    ]);
  });

  test('a gateway outside the subnet, or its first or last address, is not valid', () => {
    for (const gateway of ['10.2.0.1', '10.1.0.0', '10.1.0.255']) {
      expect(messages({ subnet: '10.1.0.0/24', gateway })).toEqual([
        'Gateway must be a host address of the subnet, such as 10.1.0.1 in 10.1.0.0/24',
      ]);
    }
  });

  test('a gateway is not compared with a subnet that is not valid', () => {
    expect(messages({ subnet: '10.1.0.1/24', gateway: '10.9.0.1' })).toEqual([
      'Subnet must be an IPv4 network, with the host part zero, such as 10.0.0.0/24',
    ]);
  });
});

describe('errors that count against a working copy', () => {
  const base = {
    hostname: 'host-00',
    iconKey: '',
    spec: experimentNodeSpec(),
  };
  const edit = (change) => {
    const data = JSON.parse(JSON.stringify(base));

    change(data.spec, data);

    return workingCopyErrors(createFormValidator(), device, data, base);
  };
  const messages = (result) => result.fields.map((error) => error.message);

  test('an imported node spec has errors in the form', () => {
    expect(
      fieldErrors(errorsFor(device, base), device).map((e) => e.message),
    ).toEqual([
      'Interface 1: Gateway must be an IPv4 address, such as 10.0.0.1',
    ]);
    // Nothing edited, nothing counts.
    expect(edit(() => {})).toEqual({ errors: [], fields: [] });
  });

  test('every error counts when the element had none', () => {
    const valid = deviceData();
    const data = { ...valid, hostname: 'web 01' };

    expect(
      messages(workingCopyErrors(createFormValidator(), device, data, valid)),
    ).toEqual(['Hostname cannot contain spaces']);
  });

  test('an edit elsewhere is not held back by them', () => {
    expect(
      edit((spec, data) => {
        spec.general.description = 'Imported';
        spec.network.interfaces[0].address = '10.0.0.2';
        data.hostname = 'host-01';
      }),
    ).toEqual({ errors: [], fields: [] });
  });

  test('an error on a field the edit changed counts', () => {
    const result = edit((spec) => {
      spec.network.interfaces[0].mac = 'zz';
    });

    expect(messages(result)).toEqual([
      'Interface 1: MAC Address must be a MAC address, such as 00:11:22:33:44:55',
    ]);
    // For JSON Forms: the error in each interface alternative, and the
    // oneOf they are under, so the field shows only its own alternative's.
    expect(
      result.errors.map((error) => `${error.instancePath} ${error.keyword}`),
    ).toEqual([
      ...Array(3).fill('/spec/network/interfaces/0/mac pattern'),
      '/spec/network/interfaces/0 oneOf',
    ]);
  });

  test('an error the edit brought about elsewhere counts', () => {
    expect(
      messages(
        edit((spec) => {
          delete spec.network.interfaces[0].address;
        }),
      ),
    ).toEqual(['Interface 1: Address must have a value']);
  });

  // An item the edit adds may have an error another item had already.
  test('an error of an added list item counts', () => {
    const missing = JSON.parse(JSON.stringify(base));

    delete missing.spec.network.interfaces[0].address;

    const data = JSON.parse(JSON.stringify(missing));

    // As Add interface makes it, then made static.
    data.spec.network.interfaces.push({
      name: 'eth1',
      type: 'ethernet',
      proto: 'static',
      mask: 24,
      vlan: 'EXP',
    });

    expect(
      workingCopyErrors(
        createFormValidator(),
        device,
        data,
        missing,
      ).fields.map((error) => error.message),
    ).toEqual(['Interface 2: Address must have a value']);
  });

  test('an error an item had still does not count once the item moves', () => {
    expect(
      edit((spec) => {
        spec.network.interfaces.unshift({
          ...spec.network.interfaces[0],
          name: 'eth1',
        });
        spec.network.interfaces.splice(0, 1);
      }).fields,
    ).toEqual([]);
  });
});
