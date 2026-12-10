<?php

declare(strict_types=1);

namespace App\Domain\SignUp\Notifications;

use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Notifications\Messages\MailMessage;
use Illuminate\Notifications\Notification;

/** Someone asked for access on the public site; replying answers them. */
final class AccessRequested extends Notification implements ShouldQueue
{
    use Queueable;

    /** @param array{name: string, email: string, company?: ?string, phone?: ?string, message?: ?string} $details */
    public function __construct(public readonly array $details)
    {
        $this->onConnection('alerts')->onQueue('alerts');
    }

    /** @return list<string> */
    public function via(object $notifiable): array
    {
        return ['mail'];
    }

    public function toMail(object $notifiable): MailMessage
    {
        $details = $this->details;
        $company = trim((string) ($details['company'] ?? ''));

        $mail = (new MailMessage)
            ->subject('Access request: '.$details['name'].($company !== '' ? ' ('.$company.')' : ''))
            ->replyTo($details['email'], $details['name'])
            ->line('Someone asked for access on the public site. Reply to this email to answer them.')
            ->line('Name: '.$details['name'])
            ->line('Email: '.$details['email']);

        if ($company !== '') {
            $mail->line('Company: '.$company);
        }
        if (filled($details['phone'] ?? null)) {
            $mail->line('Phone: '.$details['phone']);
        }
        if (filled($details['message'] ?? null)) {
            $mail->line('Message:')->line((string) $details['message']);
        }

        return $mail;
    }
}
