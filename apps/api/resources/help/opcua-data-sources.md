---
{
  "slug": "opcua-data-sources",
  "title": "Keep an OPC UA data source healthy",
  "section": "Device adapters",
  "contexts": [],
  "keywords": [
    "opc ua",
    "opcua",
    "building management",
    "bms",
    "plc",
    "point map",
    "server certificate",
    "certificate changed",
    "certificate expires",
    "refused points",
    "bad quality",
    "uncertain",
    "point limit"
  ],
  "required_capabilities": [
    "adapters.manage"
  ],
  "revision": 1,
  "summary": "An OPC UA data source collects a building's or a plant's points through a saved connection. Its **Overview** shows whether it is connected, what it reads and what went wrong lately.",
  "questions": [
    "Why did my OPC UA data source stop collecting?",
    "What does Server certificate changed mean?",
    "Why does a reading show as unknown?",
    "Which points does the server refuse?",
    "Why can't I deploy my point map?"
  ]
}
---
## Purpose
An OPC UA data source reads a server, such as a building management system or a PLC, through a saved connection, with a point map that names the equipment and readings to collect. Once it is deployed, its **Overview** shows the connection: connected or not and since when, the security in use, the points it reads, the points that are bad now, the values received in the last hour and the last ten problems.

## Before you start
Deploying, accepting a certificate and activating equipment need permission to manage devices and connections. The connection's address, sign-in and certificates are entered on the data source's **Source** tab; they are never shown again after saving.

## Steps
1. Open **Device adapters** and choose the OPC UA data source. Its **Overview** opens on the **Connection** panel.
2. If the panel says **Server certificate changed**, collecting has stopped and nothing is sent to the server. Ask the site to confirm the new certificate's fingerprint, choose **Review certificate**, compare the fingerprint and choose **Trust this certificate**. Collecting starts again on every data source that uses the connection, and the change is recorded in the activity log.
3. If a certificate expires within 30 days, the panel says so, and people who manage devices are told once by email. Ask the site to renew the server's certificate before then.
4. Open **Activity** to see the points the server refuses, by equipment and reading, with the server's reason. The rest are collected; refused points are tried again each time the connection is made.
5. To collect more points, edit the point map, run the review check and deploy the new revision.

## Expected result
A healthy data source shows **Connected**, the number of points it reads, and values arriving every few seconds for changes and at least once per reporting rhythm for every equipment. A value the server calls bad is stored as unknown with the server's reason; an uncertain value is stored with its value and labelled uncertain, and it never triggers or confirms automations or rules.

## Troubleshooting
- **Server unreachable**: check that the server is running and that the address and port are right; collecting resumes by itself when it returns.
- **Sign-in refused**: the user name, password or user certificate changed on the server; enter the new ones on the **Source** tab.
- **The platform's certificate is not trusted**: download it from the **Source** tab and add it to the server's trusted list.
- **Over the point limit**: the review check and deployment say by how many points the map is over the organization's limit. Remove readings or equipment, or ask your platform operator for a higher limit.
- **A device shows offline while the server is connected**: every value of that equipment is bad, often because the field controller behind the server has failed.

## Related guides
[Read the discovery guide](/help/discovery)
