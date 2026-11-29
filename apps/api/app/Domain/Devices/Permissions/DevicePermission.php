<?php

declare(strict_types=1);

namespace App\Domain\Devices\Permissions;

use Althinect\EnumPermission\Concerns\HasPermissionGroup;

enum DevicePermission: string
{
    use HasPermissionGroup;

    case VIEW = 'Device.view';
    case MANAGE = 'Device.manage';
    case CONNECTIONS = 'Device.manage-connections';
    case ACTIVATE = 'Device.activate';
    case COMMAND = 'Device.command';
    /** Moving devices to another organization of the billing account (spec 031); needed in both. */
    case MOVE = 'Device.move';
    /** Giving a connection its write sign-in and switching its writing (spec 040, ADR-056). */
    case WRITE_ACCESS = 'Adapter.write-access';
    /** Releasing an override somebody else made (spec 040). */
    case RELEASE_OVERRIDE = 'Device.release-override';

    /** The group the role page lists the acts of controlling equipment under (spec 040 FR-039). */
    public const CONTROL_GROUP = 'Control';

    /**
     * The permissions of controlling equipment. An organization administrator holds them
     * by default; no other built-in role does (spec 040 FR-037).
     *
     * @return list<self>
     */
    public static function control(): array
    {
        return [self::COMMAND, self::WRITE_ACCESS, self::RELEASE_OVERRIDE];
    }

    /** The role page's group for this permission. */
    public function group(): string
    {
        return in_array($this, self::control(), true) ? self::CONTROL_GROUP : self::getPermissionGroup();
    }
}
