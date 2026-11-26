# University Talks user manual

University Talks organizes talk options, scheduled events, and RSVPs for one
university. Open the address provided by your organizer; for the default local
setup it is <http://127.0.0.1:8080>.

For installation and administrative commands, see the [README](README.md).

## Roles and privacy

| Role | Available actions |
| --- | --- |
| Student / visitor | Browse the public calendar, upcoming talks, talk details, and speaker/organizer RSVP counts without an account. |
| Speaker | Visitor actions, plus browse/add talk options, edit their own options, and RSVP or withdraw. |
| Organizer | Speaker actions, plus edit any talk option, create accounts, edit/reschedule/cancel existing scheduled talks, and see attendee names and emails. |

Public pages show RSVP counts, not attendee identities. Speakers can see their own RSVP status
on each talk, but cannot browse other attendees' identities. Accounts and RSVPs
are for speakers and organizers only; student attendance is not recorded.

## Browse talks

1. Select **Calendar** for the month view.
2. Use **Previous**, **Next**, or **Today** to navigate.
3. Select a talk to read its abstract, speaker, location, start/end times, and status.
4. Select **Upcoming** for a list of future talks.

On narrow screens, the calendar displays dates with events rather than a full
seven-column grid. All event times use the university timezone shown on the
page, which may differ from your device timezone.

A **canceled** talk stays visible with its previous schedule. Do not attend
based on its old date or location.

## Sign in and sign out

1. Speakers request an account from an organizer; students do not need accounts.
   There is no public signup or university SSO.
2. Select **Sign in**, enter your account email and password, then submit.
3. Select **Sign out** when finished, especially on a shared computer.

Sessions expire after 12 hours. If you forget your password, contact an organizer
or administrator; there is no password-reset email feature. An administrator
must use the reset command described in the [README](README.md).

## Talk options

1. Sign in and select **Talk options**.
2. Browse the available titles and descriptions.
3. Use **Edit option** to update your own entries. Organizers may edit any entry.

The catalog has no Add talk option button. The existing creation form remains
available to signed-in speakers and organizers at `/options/new`.

This list is informational only. Options do not assign a speaker, need review,
or appear on the public calendar. There is no claiming or choosing a speaker
from this list.

Topic-request pages and actions are no longer available. Existing historical
requests are retained in the database, but cannot be submitted, reviewed, or
opened through the app. Scheduled and canceled talks remain visible.

## RSVP to a talk

1. Sign in and open a future **scheduled** talk.
2. Select **I'll be there**.
3. Look for **You're on the attendee list** to confirm your RSVP.
4. To withdraw, open the talk and select **Cancel my RSVP**.

There is no My attendance page. Browse the calendar or upcoming-talk list and
open a talk to check your own RSVP. These RSVPs cover speakers and organizers,
not students in the audience.

There is no capacity limit or waitlist. Repeated RSVP submissions do not create
duplicates. New RSVPs close when the talk starts or is canceled. You can still
withdraw an existing RSVP from a past or canceled talk.

Rescheduling preserves your RSVP. Cancellation also retains it until you
withdraw; a retained RSVP is not proof that you actually attended.
There are no automatic email notifications, so check talk details for changes.

## Organizer tasks

### Create accounts

1. Sign in as an organizer and select **Accounts**.
2. Enter the person's display name, email, and initial password (12-72 bytes).
3. Choose **Speaker** or **Organizer**. Organizer privileges include account
   creation and access to private attendee lists, so grant them carefully.
4. Select **Create account** and share credentials through an approved secure channel.

An existing email cannot be registered twice. Account creation does not verify
university membership or send invitations automatically.
Existing attendee-role accounts are migrated to the speaker role without
changing their passwords or removing their proposals and RSVPs.

### Reschedule existing talks

1. Open a **scheduled** talk.
2. In **Reschedule talk**, enter a future start, an end later than the start, and a location.
3. Enter local university times, then select **Save schedule**.
4. Check the public calendar and detail page.

Talks must take place entirely Monday-Friday in the university timezone.
Saturdays and Sundays are unavailable, including a Friday talk that continues
into Saturday or a multi-day talk that crosses a weekend. Ending exactly at
Saturday midnight is allowed, since no weekend time is occupied. This rule
applies to reschedules; existing events are not
automatically changed.

RSVPs are retained. Use **Edit talk** to update scheduled titles,
abstracts, speakers, and affiliations.

Missing or ambiguous local times at daylight-saving clock changes are rejected.
Choose a time outside the clock-change interval. The app does not detect room
conflicts or book rooms.

### View attendees and cancel events

- Open a talk and select **View attendee list** to see attendee names and emails.
  Treat this information as private and do not distribute it publicly.
- For a scheduled event, select **Cancel this talk**. Cancellation takes effect
  immediately, stops new RSVPs, and leaves the event labeled on the calendar.
  There is no undo or reopen action, and no cancellation email is sent.

## Troubleshooting

- **Email or password is incorrect:** check the account email and ask an
  administrator for recovery if needed.
- **Too many sign-in attempts:** wait 15 minutes before retrying.
- **Invalid CSRF token:** reload the form, sign in again if necessary, and retry.
- **Action is no longer available:** reload; another action may have changed the
  talk's status, or the RSVP deadline may have passed.
- **Highlighted form fields:** correct the indicated values and resubmit.
- **Calendar cannot load or unexpected error:** reload; if it persists, contact
  the operator with the action and approximate time. Do not share passwords.

Recurring events, calendar integrations, notifications, capacity limits, and
multi-university support are not included in this release.
