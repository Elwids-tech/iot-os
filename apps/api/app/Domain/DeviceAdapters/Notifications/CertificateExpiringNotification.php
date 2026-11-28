<?php

declare(strict_types=1);

namespace App\Domain\DeviceAdapters\Notifications;

use App\Domain\Branding\Services\MailBrand;
use App\Domain\Branding\Services\PortalLinks;
use App\Domain\Shared\Models\Organization;
use Carbon\CarbonImmutable;
use Illuminate\Bus\Queueable;
use Illuminate\Notifications\Messages\MailMessage;
use Illuminate\Notifications\Notification;

/** A certificate of an OPC UA connection expires within 30 days (spec 038 US5, T079). */
final class CertificateExpiringNotification extends Notification
{
    use Queueable;

    public function __construct(
        private readonly Organization $organization,
        private readonly string $connectionName,
        /** `server` or `platform`. */
        private readonly string $certificate,
        private readonly CarbonImmutable $expiresAt,
        private readonly ?string $adapterUuid,
    ) {}

    /** @return list<string> */
    public function via(object $notifiable): array
    {
        return ['mail'];
    }

    public function toMail(object $notifiable): MailMessage
    {
        $expired = $this->expiresAt->isPast();
        $when = $this->expiresAt->toFormattedDayDateString();
        $whose = $this->certificate === 'server' ? 'The server\'s certificate' : 'The platform\'s certificate';
        $path = $this->adapterUuid ? "organizations/{$this->organization->uuid}/device-adapters/{$this->adapterUuid}" : "organizations/{$this->organization->uuid}/device-adapters";

        return MailBrand::forOrganization($this->organization)->apply((new MailMessage)
            ->subject(sprintf('%s for "%s" %s', $whose, $this->connectionName, $expired ? 'has expired' : 'expires on '.$when))
            ->greeting($expired ? 'A connection certificate has expired' : 'A connection certificate expires soon')
            ->line(sprintf('%s for the OPC UA connection "%s" in %s %s.', $whose, $this->connectionName, $this->organization->name, $expired ? 'expired on '.$when : 'expires on '.$when))
            ->line($this->certificate === 'server'
                ? 'Ask the site to renew it. When the server presents the new certificate, collecting stops until someone accepts it on the data source.'
                : 'The server will refuse the connection once it expires. Ask your platform operator for a new one, which then goes on the server\'s trusted list.')
            ->action('Open the data source', app(PortalLinks::class)->forOrganization($this->organization, $path)));
    }
}
