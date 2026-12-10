<?php

declare(strict_types=1);

namespace App\Domain\SignUp\Http\Controllers;

use App\Domain\SignUp\Http\Requests\StoreAccessRequestRequest;
use App\Domain\SignUp\Notifications\AccessRequested;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Support\Facades\Notification;

/**
 * A request for access from the platform's public site, emailed to the platform's
 * owner (config/access_requests.php). The site posts a plain HTML form, so a browser
 * is sent back to the configured page; a JSON caller gets 202.
 */
final class AccessRequestController
{
    public function store(StoreAccessRequestRequest $request): JsonResponse|RedirectResponse
    {
        $to = (string) config('access_requests.to');
        abort_if($to === '', 404);

        // The hidden field only a bot fills: answered as sent, and nothing is emailed.
        if (! filled($request->input('website'))) {
            Notification::route('mail', $to)->notify(new AccessRequested([
                'name' => (string) $request->string('name'),
                'email' => (string) $request->string('email'),
                'company' => $request->filled('company') ? (string) $request->string('company') : null,
                'phone' => $request->filled('phone') ? (string) $request->string('phone') : null,
                'message' => $request->filled('message') ? (string) $request->string('message') : null,
            ]));
        }

        $return = (string) config('access_requests.return_url');
        if ($request->expectsJson() || $return === '') {
            return response()->json(['status' => 'sent'], 202);
        }

        return redirect()->away($return.(str_contains($return, '?') ? '&' : '?').'sent=1', 303);
    }
}
