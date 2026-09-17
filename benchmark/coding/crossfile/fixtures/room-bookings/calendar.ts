import { overlaps } from './interval';

export type Booking = { room: string; start: number; end: number; status: 'active' | 'cancelled' };

export function canBook(bookings: readonly Booking[], room: string, start: number, end: number): boolean {
  return !bookings.some(booking =>
    booking.room === room && overlaps(start, end, booking.start, booking.end));
}
